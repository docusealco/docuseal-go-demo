package server

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

// A file larger than the memory limit of the form is kept in a temporary file. The handlers work on a copy of
// the request, for which net/http does not remove such files, so the upload has to.
func TestUploadRemovesTemporaryFiles(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)

	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("files", "waiver.pdf")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte("%PDF-1.4\n"))
	_, _ = part.Write(make([]byte, maxUploadMemory+1))
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodPost, "/", &body)
	request.Header.Set("Content-Type", form.FormDataContentType())
	request = request.WithContext(context.Background()) // a copy, as the middleware makes

	uploaded, err := readUpload(httptest.NewRecorder(), request)
	if err != nil {
		t.Fatal(err)
	}
	if kept := temporaryFiles(t, dir); kept != 1 {
		t.Fatalf("%d temporary files while the upload is used, want 1", kept)
	}

	file, err := uploaded.Files[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, file)
	_ = file.Close()

	uploaded.remove()
	if kept := temporaryFiles(t, dir); kept != 0 {
		t.Errorf("%d temporary files after the upload was removed, want 0", kept)
	}
}

func TestUploadRemovesTemporaryFilesWhenRejected(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)

	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("files", "notes.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(make([]byte, maxUploadMemory+1))
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodPost, "/", &body)
	request.Header.Set("Content-Type", form.FormDataContentType())

	if _, err := readUpload(httptest.NewRecorder(), request); err == nil {
		t.Fatal("a file that is not a PDF was accepted")
	}
	if kept := temporaryFiles(t, dir); kept != 0 {
		t.Errorf("%d temporary files after the upload was rejected, want 0", kept)
	}
}

func temporaryFiles(t *testing.T, dir string) int {
	t.Helper()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	return len(entries)
}
