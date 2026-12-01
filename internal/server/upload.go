package server

import (
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/docusealco/esignature-go-demo/internal/docuseal"
)

const (
	maxUploadFiles    = 10
	maxUploadFileSize = 50 << 20
	maxUploadMemory   = 32 << 20
	// The files and a little room for the other parts of the form.
	maxUploadBytes = maxUploadFiles*maxUploadFileSize + (1 << 20)
)

var errNoFiles = invalidField("files", "Please upload at least one PDF.")

type upload struct {
	Name  string
	Files []docuseal.File
	form  *multipart.Form
}

// remove deletes the temporary files that hold the larger parts of the form. net/http does this only for the
// request it created, and the handlers get a copy of it from the session middleware.
func (u upload) remove() {
	if u.form != nil {
		_ = u.form.RemoveAll()
	}
}

// readUpload reads the PDFs of a multipart form: the repeatable "files" field and the optional "name". The files
// stay where net/http put them, in memory or in temporary files, until the caller removes the upload.
func readUpload(w http.ResponseWriter, r *http.Request) (_ upload, err error) {
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType != "multipart/form-data" {
		return upload{}, errNoFiles
	}

	lift := limitBodyTime(w, uploadTimeout)
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	err = r.ParseMultipartForm(maxUploadMemory)
	lift()
	if err != nil {
		var tooLarge *http.MaxBytesError
		switch {
		case errors.As(err, &tooLarge):
			return upload{}, invalidField("files", "Files can be up to 50 MB.")
		case bodyTimedOut(r, err):
			return upload{}, errBodyTimeout
		default:
			return upload{}, invalidField("files", "The upload could not be read.")
		}
	}
	defer func() {
		if err != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	headers := r.MultipartForm.File["files"]
	switch {
	case len(headers) == 0:
		return upload{}, errNoFiles
	case len(headers) > maxUploadFiles:
		return upload{}, invalidField("files", "You can upload up to 10 files at once.")
	}

	result := upload{
		Name:  strings.TrimSpace(r.FormValue("name")),
		Files: make([]docuseal.File, len(headers)),
		form:  r.MultipartForm,
	}
	for i, header := range headers {
		if header.Size > maxUploadFileSize {
			return upload{}, invalidField("files", "Files can be up to 50 MB.")
		}

		pdf, err := isPDF(header)
		if err != nil {
			return upload{}, err
		}
		if !pdf {
			return upload{}, invalidField("files", "Please upload PDF files only.")
		}

		result.Files[i] = docuseal.File{
			Name: header.Filename,
			Open: func() (io.ReadCloser, error) { return header.Open() },
		}
	}

	if result.Name == "" {
		first := result.Files[0].Name
		result.Name = strings.TrimSuffix(first, filepath.Ext(first))
	}

	return result, nil
}

// isPDF looks at how the file starts rather than at the type the client declared.
func isPDF(header *multipart.FileHeader) (bool, error) {
	file, err := header.Open()
	if err != nil {
		return false, err
	}
	defer func() { _ = file.Close() }()

	start := make([]byte, 512)
	n, err := io.ReadFull(file, start)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return false, err
	}

	return http.DetectContentType(start[:n]) == "application/pdf", nil
}
