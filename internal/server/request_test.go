package server

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDecodeJSON(t *testing.T) {
	type input struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}

	tests := []struct {
		name       string
		body       string
		wantStatus int
		wantField  string
		wantName   string
	}{
		{name: "object", body: `{"name": "Ann"}`, wantName: "Ann"},
		{name: "empty body", body: ""},
		{name: "unknown property", body: `{"other": true}`},
		{name: "malformed", body: `{"name": `, wantStatus: http.StatusBadRequest},
		{name: "not JSON", body: "name=Ann", wantStatus: http.StatusBadRequest},
		{name: "trailing data", body: `{"name": "Ann"} {"name": "Bob"}`, wantStatus: http.StatusBadRequest, wantName: "Ann"},
		{name: "trailing brace", body: `{"name": "Ann"}}`, wantStatus: http.StatusBadRequest, wantName: "Ann"},
		{name: "trailing space", body: `{"name": "Ann"}` + " \n", wantName: "Ann"},
		{name: "wrong type", body: `{"count": "many"}`, wantStatus: http.StatusUnprocessableEntity, wantField: "count"},
		{
			name:       "too large",
			body:       `{"name": "` + strings.Repeat("a", maxJSONBytes) + `"}`,
			wantStatus: http.StatusRequestEntityTooLarge,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var got input
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(test.body))

			err := decodeJSON(recorder, request, &got)

			status := 0
			var (
				apiErr   *apiError
				tooLarge *http.MaxBytesError
			)
			switch {
			case errors.As(err, &apiErr):
				status = apiErr.Status
			case errors.As(err, &tooLarge):
				status = http.StatusRequestEntityTooLarge
			case err != nil:
				t.Fatalf("unexpected error %v", err)
			}

			if status != test.wantStatus {
				t.Errorf("status = %d, want %d", status, test.wantStatus)
			}
			if test.wantField != "" && (apiErr == nil || len(apiErr.Errors[test.wantField]) != 1) {
				t.Errorf("errors = %v, want a message for %q", apiErr, test.wantField)
			}
			if got.Name != test.wantName {
				t.Errorf("name = %q, want %q", got.Name, test.wantName)
			}
		})
	}
}

func TestPathID(t *testing.T) {
	tests := []struct {
		value string
		want  int64
	}{
		{"1", 1},
		{"42", 42},
		{"9223372036854775807", 9223372036854775807},
		{"", 0},
		{"5.0", 0},
		{"1e1", 0},
		{"0x10", 0},
		{" 5", 0},
		{"abc", 0},
		{"9223372036854775808", 0},
	}

	for _, test := range tests {
		t.Run(test.value, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/", nil)
			request.SetPathValue("id", test.value)

			got, err := pathID(request)
			if got != test.want {
				t.Errorf("pathID() = %d, want %d", got, test.want)
			}
			if (err != nil) != (test.want == 0) {
				t.Errorf("pathID() error = %v", err)
			}
			if err != nil && !errors.Is(err, errNotFound) {
				t.Errorf("pathID() error = %v, want errNotFound", err)
			}
		})
	}
}

func TestPageParam(t *testing.T) {
	tests := []struct {
		query string
		want  int32
	}{
		{"", 1},
		{"page=1", 1},
		{"page=7", 7},
		{"page=0", 0},
		{"page=-2", 0},
		{"page=2.5", 0},
		{"page=abc", 0},
		{"page=99999999999999999999", 0},
	}

	for _, test := range tests {
		t.Run(test.query, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/?"+test.query, nil)

			got, err := pageParam(request)
			if got != test.want {
				t.Errorf("pageParam() = %d, want %d", got, test.want)
			}
			if (err != nil) != (test.want == 0) {
				t.Errorf("pageParam() error = %v", err)
			}
		})
	}
}

func TestNewPage(t *testing.T) {
	double := func(n int) int { return n * 2 }

	full := newPage(make([]int, pageSize+1), 2, double)
	if len(full.Data) != pageSize || !full.HasNextPage || full.Page != 2 {
		t.Errorf("unexpected page %+v", full)
	}

	last := newPage([]int{1, 2}, 3, double)
	if len(last.Data) != 2 || last.Data[1] != 4 || last.HasNextPage {
		t.Errorf("unexpected page %+v", last)
	}

	empty := newPage([]int(nil), 1, double)
	if empty.Data == nil || len(empty.Data) != 0 {
		t.Errorf("data = %v, want an empty list", empty.Data)
	}
}

func TestValidation(t *testing.T) {
	var v validation
	if v.err() != nil {
		t.Fatal("an empty validation is not an error")
	}

	v.add("signers", "Please enter a name for every signer.")
	v.add("signers", "Please enter a name for every signer.")
	v.add("signers", "Please enter a valid email address.")
	v.add("name", "Please enter the name.")

	var apiErr *apiError
	if !errors.As(v.err(), &apiErr) {
		t.Fatalf("err = %v, want *apiError", v.err())
	}
	if apiErr.Status != http.StatusUnprocessableEntity || apiErr.Message != "Please enter a name for every signer." {
		t.Errorf("unexpected error %+v", apiErr)
	}
	if len(apiErr.Errors["signers"]) != 2 || len(apiErr.Errors["name"]) != 1 {
		t.Errorf("errors = %v, want each distinct message once", apiErr.Errors)
	}
}

// A read deadline that passes while the handler still runs makes net/http cancel the request context, which
// would cut short the work after the body, such as a call to DocuSeal. A request without a body shows it: there
// the server is already waiting for the next request on the connection.
func TestLimitBodyTimeIsLifted(t *testing.T) {
	const timeout = 50 * time.Millisecond

	contextErr := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lift := limitBodyTime(w, timeout)
		_, _ = io.Copy(io.Discard, r.Body)
		lift()

		time.Sleep(3 * timeout)
		contextErr <- r.Context().Err()
	}))
	defer server.Close()

	response, err := http.Post(server.URL, "application/json", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()

	if err := <-contextErr; err != nil {
		t.Errorf("the request context ended after the body was read: %v", err)
	}
}
