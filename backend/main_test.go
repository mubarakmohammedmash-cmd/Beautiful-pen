package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHandleHealth(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	rec := httptest.NewRecorder()

	handleHealth(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("got status %d, want %d", rec.Code, http.StatusOK)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("missing no-store cache header")
	}
}

func TestServeOpenGraphImage(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/og-image.jpg", nil)
	rec := httptest.NewRecorder()

	serveStaticFile("frontend/og-image.jpg", "image/jpeg")(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("got status %d, want %d", rec.Code, http.StatusOK)
	}
	if got := rec.Header().Get("Content-Type"); got != "image/jpeg" {
		t.Fatalf("got content type %q, want image/jpeg", got)
	}
	if rec.Body.Len() == 0 {
		t.Fatal("expected Open Graph image response body")
	}
}

func TestServeBrandImages(t *testing.T) {
	assets := []struct {
		urlPath     string
		filePath    string
		contentType string
	}{
		{"/images/logo.png", "frontend/images/logo.png", "image/png"},
		{"/images/favicon.png", "frontend/images/favicon.png", "image/png"},
		{"/images/og-image.jpg", "frontend/images/og-image.jpg", "image/jpeg"},
		{"/favicon.png", "frontend/favicon.png", "image/png"},
	}

	for _, asset := range assets {
		req := httptest.NewRequest(http.MethodGet, asset.urlPath, nil)
		rec := httptest.NewRecorder()
		serveStaticFile(asset.filePath, asset.contentType)(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("%s: got status %d, want %d", asset.urlPath, rec.Code, http.StatusOK)
		}
		if got := rec.Header().Get("Content-Type"); got != asset.contentType {
			t.Fatalf("%s: got content type %q, want %q", asset.urlPath, got, asset.contentType)
		}
		if rec.Body.Len() == 0 {
			t.Fatalf("%s: expected non-empty response body", asset.urlPath)
		}
	}
}

func TestHandleContactRejectsInvalidRequests(t *testing.T) {
	tests := []struct {
		name        string
		method      string
		contentType string
		body        string
		wantStatus  int
	}{
		{name: "wrong method", method: http.MethodGet, contentType: "application/json", body: `{}`, wantStatus: http.StatusMethodNotAllowed},
		{name: "wrong content type", method: http.MethodPost, contentType: "text/plain", body: `{}`, wantStatus: http.StatusUnsupportedMediaType},
		{name: "malformed json", method: http.MethodPost, contentType: "application/json", body: `{`, wantStatus: http.StatusBadRequest},
		{name: "unknown field", method: http.MethodPost, contentType: "application/json", body: `{"name":"Test","phone":"08012345678","message":"Hello","unknown":true}`, wantStatus: http.StatusBadRequest},
		{name: "multiple json values", method: http.MethodPost, contentType: "application/json", body: `{} {}`, wantStatus: http.StatusBadRequest},
		{name: "missing required fields", method: http.MethodPost, contentType: "application/json", body: `{"name":"","phone":"","message":""}`, wantStatus: http.StatusBadRequest},
		{name: "invalid email", method: http.MethodPost, contentType: "application/json", body: `{"name":"Test","phone":"08012345678","email":"not-an-email","message":"Hello"}`, wantStatus: http.StatusBadRequest},
		{name: "invalid phone", method: http.MethodPost, contentType: "application/json", body: `{"name":"Test","phone":"letters-only","message":"Hello"}`, wantStatus: http.StatusBadRequest},
		{name: "header injection", method: http.MethodPost, contentType: "application/json", body: `{"name":"Test","phone":"08012345678","subject":"Work\r\nBCC: victim@example.com","message":"Hello"}`, wantStatus: http.StatusBadRequest},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest(test.method, "/api/contact", bytes.NewBufferString(test.body))
			req.Header.Set("Content-Type", test.contentType)
			rec := httptest.NewRecorder()

			handleContact(rec, req)

			if rec.Code != test.wantStatus {
				t.Fatalf("got status %d, want %d; body=%s", rec.Code, test.wantStatus, rec.Body.String())
			}
		})
	}
}

func TestLoadEnvironment(t *testing.T) {
	key := "BEAUTIFUL_PEN_TEST_ENV"
	t.Setenv(key, "")

	fileName := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(fileName, []byte("# test\n"+key+"=\"loaded value\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := loadEnvironment(fileName); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv(key); got != "loaded value" {
		t.Fatalf("got %q, want %q", got, "loaded value")
	}
}

func TestDispatchEmailRequiresConfiguredFormspreeEndpoint(t *testing.T) {
	t.Setenv("FORMSPREE_ENDPOINT", "https://example.com/not-the-formspree-form")

	err := dispatchEmail("Test Sender", "", "08012345678", "Website enquiry", "Hello")
	if err == nil || !strings.Contains(err.Error(), "configured Formspree endpoint") {
		t.Fatalf("got error %v, want configured Formspree endpoint error", err)
	}
}
