package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
			contactLimiter.reset()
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

func TestHandleIndex(t *testing.T) {
	tests := []struct {
		name       string
		method     string
		path       string
		wantStatus int
	}{
		{name: "get index", method: http.MethodGet, path: "/", wantStatus: http.StatusOK},
		{name: "not found", method: http.MethodGet, path: "/does-not-exist", wantStatus: http.StatusNotFound},
		{name: "method not allowed", method: http.MethodPost, path: "/", wantStatus: http.StatusMethodNotAllowed},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest(test.method, test.path, nil)
			rec := httptest.NewRecorder()
			handleIndex(rec, req)
			if rec.Code != test.wantStatus {
				t.Fatalf("got status %d, want %d", rec.Code, test.wantStatus)
			}
		})
	}
}

func TestHandleContactHoneypot(t *testing.T) {
	contactLimiter.reset()
	t.Cleanup(contactLimiter.reset)

	body := `{"name":"Bot","phone":"08012345678","message":"Buy links","website":"https://spam.example"}`
	req := httptest.NewRequest(http.MethodPost, "/api/contact", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	handleContact(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("got status %d, want %d; body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
}

func TestHandleContactRateLimit(t *testing.T) {
	contactLimiter.reset()
	t.Cleanup(contactLimiter.reset)

	for i := 0; i < rateLimitMax; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/contact", bytes.NewBufferString(`{}`))
		req.RemoteAddr = "203.0.113.10:12345"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handleContact(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("request %d: got status %d, want %d", i+1, rec.Code, http.StatusBadRequest)
		}
	}

	req := httptest.NewRequest(http.MethodPost, "/api/contact", bytes.NewBufferString(`{}`))
	req.RemoteAddr = "203.0.113.10:12345"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handleContact(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("excess request: got status %d, want %d", rec.Code, http.StatusTooManyRequests)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("expected Retry-After header on 429 response")
	}
}

func TestIPRateLimiterWindowExpiry(t *testing.T) {
	limiter := newIPRateLimiter(2, time.Minute)
	start := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

	if !limiter.allow("198.51.100.1", start) || !limiter.allow("198.51.100.1", start.Add(10*time.Second)) {
		t.Fatal("expected first two requests within window to be allowed")
	}
	if limiter.allow("198.51.100.1", start.Add(20*time.Second)) {
		t.Fatal("expected third request within window to be rejected")
	}
	if !limiter.allow("198.51.100.1", start.Add(61*time.Second)) {
		t.Fatal("expected request after window expiry to be allowed")
	}
}

func TestBuildFormspreePayloadOmitsEmptyReplyTo(t *testing.T) {
	noEmail := buildFormspreePayload("Ada", "", "08012345678", "Roofing", "Details")
	if noEmail.ReplyTo != "" {
		t.Fatalf("got ReplyTo %q, want empty string", noEmail.ReplyTo)
	}
	if noEmail.Email == "" {
		t.Fatal("expected fallback Email when senderEmail is empty")
	}

	withEmail := buildFormspreePayload("Ada", "ada@example.com", "08012345678", "Roofing", "Details")
	if withEmail.ReplyTo != "ada@example.com" {
		t.Fatalf("got ReplyTo %q, want ada@example.com", withEmail.ReplyTo)
	}
}

func TestFormatContactMessageAndSaveSubmissionToDir(t *testing.T) {
	req := ContactRequest{
		Name:             "Ada",
		Phone:            "08012345678",
		Location:         "Abuja",
		Budget:           "₦5,000,000",
		PreferredContact: "whatsapp",
		Message:          "3-bedroom duplex",
	}
	formatted := formatContactMessage(req)
	for _, want := range []string{"Project location: Abuja", "Estimated budget: ₦5,000,000", "Preferred contact method: whatsapp", "Project description: 3-bedroom duplex"} {
		if !strings.Contains(formatted, want) {
			t.Fatalf("formatted message missing %q: %s", want, formatted)
		}
	}

	dir := t.TempDir()
	if err := saveSubmissionToDir(dir, req); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "submissions.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		ReceivedAt time.Time `json:"received_at"`
		ContactRequest
	}
	if err := json.Unmarshal(bytes.TrimSpace(raw), &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Name != "Ada" || saved.Location != "Abuja" || saved.ReceivedAt.IsZero() {
		t.Fatalf("unexpected saved record: %+v", saved)
	}
}
