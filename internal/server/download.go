package server

import (
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
)

// sendRemoteFile streams a file that DocuSeal hosts to the client as a download.
func (s *Server) sendRemoteFile(w http.ResponseWriter, r *http.Request, fileURL string) error {
	if fileURL == "" {
		return errNotFound
	}

	request, err := http.NewRequestWithContext(r.Context(), http.MethodGet, fileURL, nil)
	if err != nil {
		s.logger.ErrorContext(r.Context(), "file download failed", "error", err)

		return errUnavailable
	}

	response, err := s.downloads.Do(request)
	if err != nil {
		s.logger.ErrorContext(r.Context(), "file download failed", "error", err)

		return errUnavailable
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK {
		s.logger.ErrorContext(r.Context(), "file download failed", "status", response.StatusCode)

		return errUnavailable
	}

	filename := "document.pdf"
	if parsed, err := url.Parse(fileURL); err == nil && path.Base(parsed.Path) != "/" && path.Base(parsed.Path) != "." {
		filename = path.Base(parsed.Path)
	}

	contentType := response.Header.Get("Content-Type")
	if contentType == "" {
		contentType = "application/pdf"
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	if response.ContentLength >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(response.ContentLength, 10))
	}

	// The status is already sent, so a failure while streaming cannot be reported in the response. Aborting the
	// handler makes net/http break the connection, and the client sees an incomplete download rather than a
	// truncated file that looks whole.
	if _, err := io.Copy(w, response.Body); err != nil {
		s.logger.WarnContext(r.Context(), "file download interrupted", "error", err)
		panic(http.ErrAbortHandler)
	}

	return nil
}
