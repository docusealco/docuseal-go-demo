package server

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	pageSize     = 10
	maxJSONBytes = 1 << 20
	dateLayout   = time.DateOnly
)

var emailPattern = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)

// decodeJSON reads a JSON body into dst. An empty body leaves dst untouched, so validation reports what is missing.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	if contentType := r.Header.Get("Content-Type"); contentType != "" {
		if mediaType, _, _ := mime.ParseMediaType(contentType); mediaType != "application/json" {
			return errNotJSON
		}
	}

	defer limitBodyTime(w, bodyTimeout)()

	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBytes))
	err := decoder.Decode(dst)
	if err == nil {
		// The body is one JSON value: reading on must find its end.
		if err = decoder.Decode(&json.RawMessage{}); err == nil {
			return errNotJSON
		}
	}

	var (
		typeErr  *json.UnmarshalTypeError
		tooLarge *http.MaxBytesError
	)

	switch {
	case errors.Is(err, io.EOF):
		return nil
	case bodyTimedOut(r, err):
		return errBodyTimeout
	case errors.As(err, &tooLarge):
		return err
	case errors.As(err, &typeErr) && typeErr.Field != "":
		return invalidField(typeErr.Field, "The value of "+typeErr.Field+" is not valid.")
	default:
		return errNotJSON
	}
}

// pathID reads the {id} path value. A path that does not name a record is not found.
func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, errNotFound
	}

	return id, nil
}

// pageParam reads ?page=, which is 1 when absent.
func pageParam(r *http.Request) (int32, error) {
	value := r.URL.Query().Get("page")
	if value == "" {
		return 1, nil
	}

	number, err := strconv.ParseInt(value, 10, 32)
	if err != nil || number < 1 || number > math.MaxInt32/pageSize {
		return 0, &apiError{Status: http.StatusBadRequest, Message: "The page must be a positive number."}
	}

	return int32(number), nil
}

// page is one page of a list.
type page[T any] struct {
	Data        []T   `json:"data"`
	Page        int32 `json:"page"`
	HasNextPage bool  `json:"hasNextPage"`
}

// newPage cuts the extra row that was fetched to learn whether another page follows, and converts the rest.
func newPage[Row, T any](rows []Row, number int32, convert func(Row) T) page[T] {
	hasNextPage := len(rows) > pageSize
	if hasNextPage {
		rows = rows[:pageSize]
	}

	data := make([]T, len(rows))
	for i, row := range rows {
		data[i] = convert(row)
	}

	return page[T]{Data: data, Page: number, HasNextPage: hasNextPage}
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func isEmail(email string) bool {
	return emailPattern.MatchString(email)
}

// today is the current date in UTC, which is how a date column is read from the database.
func today() time.Time {
	return time.Now().UTC().Truncate(24 * time.Hour)
}

// optionalString tells a JSON property that is absent from one that is null.
type optionalString struct {
	Set   bool
	Value *string
}

func (o *optionalString) UnmarshalJSON(data []byte) error {
	o.Set = true

	return json.Unmarshal(data, &o.Value)
}

// deref reads an optional JSON string; null and absent are the empty string.
func deref(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

// nullable stores an empty string as NULL.
func nullable(value string) *string {
	if value == "" {
		return nil
	}

	return &value
}
