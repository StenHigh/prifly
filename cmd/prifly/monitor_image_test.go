package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMonitorInlineImageUsesSavedBytes(t *testing.T) {
	t.Parallel()
	for _, item := range []struct {
		payload []byte
		media   string
	}{
		{[]byte("\x89PNG\r\n\x1a\n"), "image/png"},
		{[]byte("GIF89a"), "image/gif"},
		{[]byte("<svg></svg>"), ""},
		{[]byte("<html>screen.png</html>"), ""},
	} {
		response := httptest.NewRecorder()
		writeMonitorInlineImage(response, item.payload)
		if item.media == "" {
			if response.Code != http.StatusUnsupportedMediaType {
				t.Fatalf("inline non-image response = %d", response.Code)
			}
			continue
		}
		if response.Code != http.StatusOK || response.Header().Get("Content-Type") != item.media ||
			response.Header().Get("X-Content-Type-Options") != "nosniff" || !bytes.Equal(response.Body.Bytes(), item.payload) {
			t.Fatalf("unexpected inline %s response: %v", item.media, response.Result())
		}
	}
}
