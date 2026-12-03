package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

type ContactRequest struct {
	Name            string `json:"name"`
	Email           string `json:"email"`
	Phone           string `json:"phone"`
	Location        string `json:"location"`
	Subject         string `json:"subject"`
	Budget           string `json:"budget"`
	PreferredContact string `json:"preferredContact"`
	Message          string `json:"message"`
	Website          string `json:"website,omitempty"`
}

type APIResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
}

const (
	TargetEmail        = "mubarakmohammedmash@gmail.com"
	TargetPhone        = "08133059431"
	FormspreeEndpoint  = "https://formspree.io/f/xeagwrzv"
	DefaultGeminiModel = "gemini-2.5-flash"
	rateLimitMax       = 5
	rateLimitWindow    = 10 * time.Minute
)

type ipRateLimiter struct {
	mu       sync.Mutex
	requests map[string][]time.Time
	limit    int
	window   time.Duration
}

func newIPRateLimiter(limit int, window time.Duration) *ipRateLimiter {
	return &ipRateLimiter{
		requests: make(map[string][]time.Time),
		limit:    limit,
		window:   window,
	}
}

func (l *ipRateLimiter) allow(ip string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	cutoff := now.Add(-l.window)
	for k, times := range l.requests {
		var kept []time.Time
		for _, t := range times {
			if t.After(cutoff) {
				kept = append(kept, t)
			}
		}
		if len(kept) == 0 {
			delete(l.requests, k)
		} else {
			l.requests[k] = kept
		}
	}

	var recent []time.Time
	for _, t := range l.requests[ip] {
		if t.After(cutoff) {
			recent = append(recent, t)
		}
	}
	if len(recent) >= l.limit {
		l.requests[ip] = recent
		return false
	}
	l.requests[ip] = append(recent, now)
	return true
}

func (l *ipRateLimiter) reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.requests = make(map[string][]time.Time)
}

var (
	submissionMutex    sync.Mutex
	contactLimiter     = newIPRateLimiter(rateLimitMax, rateLimitWindow)
	adminAuthLimiter   = newIPRateLimiter(10, 10*time.Minute)
	geminiEndpointBase = "https://generativelanguage.googleapis.com/v1beta/models"
)

var phoneCharacters = regexp.MustCompile(`^[0-9+\-\s()]{7,30}$`)

func main() {
	if err := loadEnvironment(projectFile("backend", ".env")); err != nil {
		log.Printf("[CONFIG] %v", err)
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", handleIndex)
	mux.HandleFunc("/admin", handleAdminPage)
	mux.HandleFunc("/admin/contract", handleAdminPage)
	mux.HandleFunc("/api/contact", handleContact)
	mux.HandleFunc("/api/admin/enquiries", handleAdminEnquiries)
	mux.HandleFunc("/api/admin/draft-contract", handleAdminDraftContract)
	mux.HandleFunc("/api/admin/modify-draft", handleAdminModifyDraft)
	mux.HandleFunc("/api/admin/chat", handleAdminChat)
	mux.HandleFunc("/api/health", handleHealth)
	mux.HandleFunc("/favicon.svg", serveStaticFile("frontend/favicon.svg", "image/svg+xml"))
	mux.HandleFunc("/favicon.png", serveStaticFile("frontend/favicon.png", "image/png"))
	mux.HandleFunc("/logo.svg", serveStaticFile("frontend/logo.svg", "image/svg+xml"))
	mux.HandleFunc("/og-image.jpg", serveStaticFile("frontend/og-image.jpg", "image/jpeg"))
	mux.HandleFunc("/images/logo.png", serveStaticFile("frontend/images/logo.png", "image/png"))
	mux.HandleFunc("/images/favicon.png", serveStaticFile("frontend/images/favicon.png", "image/png"))
	mux.HandleFunc("/images/og-image.jpg", serveStaticFile("frontend/images/og-image.jpg", "image/jpeg"))
	mux.HandleFunc("/sitemap.xml", serveStaticFile("frontend/sitemap.xml", "application/xml"))
	mux.HandleFunc("/robots.txt", serveStaticFile("frontend/robots.txt", "text/plain"))

	server := &http.Server{
		Addr:         ":" + port,
		Handler:      securityHeaders(mux),
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 60 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			log.Printf("[SHUTDOWN] %v", err)
		}
	}()

	log.Printf("==================================================")
	log.Printf("THE BEAUTIFUL PEN INTEGRATED SERVICES LIMITED - Server running on http://localhost:%s", port)
	log.Printf("Target Email: %s", TargetEmail)
	log.Printf("Target Phone: %s", TargetPhone)
	log.Printf("==================================================")

	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("Server launch failed: %v", err)
	}
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		w.Header().Set("X-XSS-Protection", "0")
		next.ServeHTTP(w, r)
	})
}

func handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	http.ServeFile(w, r, projectFile("frontend", "index.html"))
}

func handleContact(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")

	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		json.NewEncoder(w).Encode(APIResponse{Success: false, Message: "Method not allowed"})
		return
	}

	if !contactLimiter.allow(clientIP(r), time.Now().UTC()) {
		w.Header().Set("Retry-After", "600")
		w.WriteHeader(http.StatusTooManyRequests)
		json.NewEncoder(w).Encode(APIResponse{Success: false, Message: "Too many enquiries sent from this connection. Please wait a few minutes or call/WhatsApp us directly."})
		return
	}

	contentType := r.Header.Get("Content-Type")
	if contentType == "" || !strings.HasPrefix(strings.ToLower(strings.TrimSpace(contentType)), "application/json") {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		json.NewEncoder(w).Encode(APIResponse{Success: false, Message: "Content-Type must be application/json."})
		return
	}

	body := http.MaxBytesReader(w, r.Body, 1024*1024)
	defer body.Close()

	var req ContactRequest
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(APIResponse{Success: false, Message: "Please provide valid enquiry details."})
		return
	}

	var extra interface{}
	if err := decoder.Decode(&extra); err != io.EOF {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(APIResponse{Success: false, Message: "Invalid JSON request."})
		return
	}

	req.Name = strings.TrimSpace(req.Name)
	req.Email = strings.TrimSpace(req.Email)
	req.Phone = strings.TrimSpace(req.Phone)
	req.Location = strings.TrimSpace(req.Location)
	req.Subject = strings.TrimSpace(req.Subject)
	req.Budget = strings.TrimSpace(req.Budget)
	req.PreferredContact = strings.TrimSpace(req.PreferredContact)
	req.Message = strings.TrimSpace(req.Message)
	req.Website = strings.TrimSpace(req.Website)

	if req.Website != "" {
		// Honeypot field filled by automated bots; ignore without storing or emailing.
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(APIResponse{Success: true, Message: "Thank you! Your enquiry was submitted successfully."})
		return
	}

	if req.Name == "" || req.Phone == "" || req.Message == "" {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(APIResponse{Success: false, Message: "Name, phone number and message are required."})
		return
	}
	if len(req.Name) > 100 || len(req.Message) > 5000 || len(req.Subject) > 200 || len(req.Phone) > 30 ||
		len(req.Location) > 200 || len(req.Budget) > 100 {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(APIResponse{Success: false, Message: "One or more fields are too long."})
		return
	}
	if req.PreferredContact != "" && req.PreferredContact != "phone" &&
		req.PreferredContact != "whatsapp" && req.PreferredContact != "email" {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(APIResponse{Success: false, Message: "Please choose a valid preferred contact method."})
		return
	}
	if req.PreferredContact == "email" && req.Email == "" {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(APIResponse{Success: false, Message: "Please provide an email address for email contact."})
		return
	}
	if req.Email != "" {
		address, err := mail.ParseAddress(req.Email)
		if err != nil || address.Address != req.Email || len(req.Email) > 254 {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(APIResponse{Success: false, Message: "Please provide a valid email address."})
			return
		}
		req.Email = address.Address
	}
	if !phoneCharacters.MatchString(req.Phone) {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(APIResponse{Success: false, Message: "Please provide a valid phone number."})
		return
	}
	for name, value := range map[string]string{
		"name": req.Name, "email": req.Email, "phone": req.Phone, "location": req.Location,
		"subject": req.Subject, "budget": req.Budget, "preferred contact": req.PreferredContact,
		"message": req.Message,
	} {
		if strings.ContainsRune(value, '\x00') ||
			(strings.Contains(value, "\r") || strings.Contains(value, "\n")) && name != "message" {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(APIResponse{Success: false, Message: "One or more fields contain invalid characters."})
			return
		}
	}
	if req.Subject == "" {
		req.Subject = "Website enquiry"
	}

	if err := dispatchEmail(req.Name, req.Email, req.Phone, req.Subject, formatContactMessage(req)); err != nil {
		log.Printf("[EMAIL ERROR] %v", err)
		w.WriteHeader(http.StatusBadGateway)
		json.NewEncoder(w).Encode(APIResponse{Success: false, Message: "Your enquiry was received, but email delivery is temporarily unavailable."})
		return
	}

	if err := saveSubmission(req); err != nil {
		log.Printf("[SUBMISSION STORAGE ERROR] %v", err)
		w.WriteHeader(http.StatusServiceUnavailable)
		json.NewEncoder(w).Encode(APIResponse{Success: false, Message: "The enquiry system is temporarily unavailable. Please call or WhatsApp us."})
		return
	}

	w.WriteHeader(http.StatusOK)
	contactMethod := req.PreferredContact
	if contactMethod == "" {
		contactMethod = "your preferred contact method"
	}
	json.NewEncoder(w).Encode(APIResponse{Success: true, Message: "Thank you! Your enquiry was submitted successfully. We will contact you via " + contactMethod + "."})
}

func formatContactMessage(req ContactRequest) string {
	var details []string
	if req.Location != "" {
		details = append(details, "Project location: "+req.Location)
	}
	if req.Budget != "" {
		details = append(details, "Estimated budget: "+req.Budget)
	}
	if req.PreferredContact != "" {
		details = append(details, "Preferred contact method: "+req.PreferredContact)
	}
	details = append(details, "Project description: "+req.Message)
	return strings.Join(details, "\n")
}

func handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		json.NewEncoder(w).Encode(APIResponse{Success: false, Message: "Method not allowed"})
		return
	}
	json.NewEncoder(w).Encode(APIResponse{Success: true, Message: "Backend online"})
}

type formspreePayload struct {
	Name         string `json:"name"`
	Email        string `json:"email"`
	Phone        string `json:"phone"`
	Subject      string `json:"subject"`
	Message      string `json:"message"`
	ReplyTo      string `json:"_replyto,omitempty"`
	EmailSubject string `json:"_subject"`
}

func buildFormspreePayload(senderName, senderEmail, senderPhone, subject, bodyContent string) formspreePayload {
	senderName = strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ").Replace(senderName))
	senderEmail = strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ").Replace(senderEmail))
	senderPhone = strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ").Replace(senderPhone))
	subject = strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ").Replace(subject))
	if subject == "" {
		subject = "Website enquiry"
	}
	replyTo := senderEmail
	if senderEmail == "" {
		senderEmail = "no-reply@thebeautifulpen.com"
	}

	return formspreePayload{
		Name:         senderName,
		Email:        senderEmail,
		Phone:        senderPhone,
		Subject:      subject,
		Message:      bodyContent,
		ReplyTo:      replyTo,
		EmailSubject: "[THE BEAUTIFUL PEN WEBSITE] " + subject,
	}
}

func dispatchEmail(senderName, senderEmail, senderPhone, subject, bodyContent string) error {
	endpoint := os.Getenv("FORMSPREE_ENDPOINT")
	if endpoint == "" {
		endpoint = FormspreeEndpoint
	}
	if endpoint != FormspreeEndpoint {
		return errors.New("FORMSPREE_ENDPOINT must use the configured Formspree endpoint")
	}

	payload := buildFormspreePayload(senderName, senderEmail, senderPhone, subject, bodyContent)

	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode Formspree request: %w", err)
	}

	request, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(string(body)))
	if err != nil {
		return fmt.Errorf("create Formspree request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")

	client := &http.Client{Timeout: 15 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("send Formspree request: %w", err)
	}
	defer response.Body.Close()

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		responseBody, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		message := strings.TrimSpace(string(responseBody))
		if message == "" {
			message = response.Status
		}
		return fmt.Errorf("Formspree returned HTTP %d: %s", response.StatusCode, message)
	}

	return nil
}

type SubmissionRecord struct {
	ReceivedAt time.Time `json:"received_at"`
	ContactRequest
}

type ContractDraftRequest struct {
	DocumentType            string `json:"documentType"`
	ClientName              string `json:"clientName"`
	ClientPhone             string `json:"clientPhone"`
	ClientEmail             string `json:"clientEmail"`
	ClientAddress           string `json:"clientAddress"`
	ServiceCategory         string `json:"serviceCategory"`
	SiteLocation            string `json:"siteLocation"`
	ContractSum             string `json:"contractSum"`
	PaymentTerms            string `json:"paymentTerms"`
	MaterialsResponsibility string `json:"materialsResponsibility"`
	StartDate               string `json:"startDate"`
	CompletionTimeline      string `json:"completionTimeline"`
	ScopeSummary            string `json:"scopeSummary"`
	SpecialNotes            string `json:"specialNotes"`
}

type ContractDraftResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message,omitempty"`
	Draft   string `json:"draft,omitempty"`
	Model   string `json:"model,omitempty"`
}

type ModifyDraftRequest struct {
	Draft       string `json:"draft"`
	SelectedText string `json:"selectedText"`
	Instruction string `json:"instruction"`
}

type ModifyDraftResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message,omitempty"`
	Draft   string `json:"draft,omitempty"`
	Model   string `json:"model,omitempty"`
}

type ChatRequest struct {
	Message string `json:"message"`
	Draft   string `json:"draft"`
}

type ChatResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message,omitempty"`
	Reply   string `json:"reply,omitempty"`
	Model   string `json:"model,omitempty"`
}

func handleAdminPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	http.ServeFile(w, r, projectFile("frontend", "admin.html"))
}

func requireAdminAuth(w http.ResponseWriter, r *http.Request) bool {
	expected := strings.TrimSpace(os.Getenv("ADMIN_PASSWORD"))
	if expected == "" {
		w.WriteHeader(http.StatusServiceUnavailable)
		json.NewEncoder(w).Encode(APIResponse{Success: false, Message: "Admin tools are not configured. Set ADMIN_PASSWORD in backend/.env or your server environment."})
		return false
	}

	ip := clientIP(r)
	provided := strings.TrimSpace(r.Header.Get("X-Admin-Password"))
	if provided == "" {
		if auth := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(auth), "bearer ") {
			provided = strings.TrimSpace(auth[7:])
		}
	}

	if subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) != 1 {
		if !adminAuthLimiter.allow(ip, time.Now().UTC()) {
			w.Header().Set("Retry-After", "600")
			w.WriteHeader(http.StatusTooManyRequests)
			json.NewEncoder(w).Encode(APIResponse{Success: false, Message: "Too many failed login attempts. Please wait a few minutes and try again."})
			return false
		}
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(APIResponse{Success: false, Message: "Invalid admin password."})
		return false
	}

	return true
}

func handleAdminEnquiries(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")

	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		json.NewEncoder(w).Encode(APIResponse{Success: false, Message: "Method not allowed"})
		return
	}
	if !requireAdminAuth(w, r) {
		return
	}

	records, err := loadSubmissionsFromDir(projectFile("backend", "data"), 50)
	if err != nil {
		log.Printf("[ADMIN ENQUIRIES ERROR] %v", err)
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(APIResponse{Success: false, Message: "Unable to load saved enquiries."})
		return
	}

	json.NewEncoder(w).Encode(struct {
		Success   bool               `json:"success"`
		Enquiries []SubmissionRecord `json:"enquiries"`
	}{
		Success:   true,
		Enquiries: records,
	})
}

func handleAdminDraftContract(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")

	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		json.NewEncoder(w).Encode(ContractDraftResponse{Success: false, Message: "Method not allowed"})
		return
	}
	if !requireAdminAuth(w, r) {
		return
	}

	contentType := r.Header.Get("Content-Type")
	if contentType == "" || !strings.HasPrefix(strings.ToLower(strings.TrimSpace(contentType)), "application/json") {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		json.NewEncoder(w).Encode(ContractDraftResponse{Success: false, Message: "Content-Type must be application/json."})
		return
	}

	body := http.MaxBytesReader(w, r.Body, 1024*1024)
	defer body.Close()

	var req ContractDraftRequest
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(ContractDraftResponse{Success: false, Message: "Invalid contract request payload."})
		return
	}
	var extra interface{}
	if err := decoder.Decode(&extra); err != io.EOF {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(ContractDraftResponse{Success: false, Message: "Invalid JSON request."})
		return
	}

	req.DocumentType = strings.TrimSpace(req.DocumentType)
	req.ClientName = strings.TrimSpace(req.ClientName)
	req.ClientPhone = strings.TrimSpace(req.ClientPhone)
	req.ClientEmail = strings.TrimSpace(req.ClientEmail)
	req.ClientAddress = strings.TrimSpace(req.ClientAddress)
	req.ServiceCategory = strings.TrimSpace(req.ServiceCategory)
	req.SiteLocation = strings.TrimSpace(req.SiteLocation)
	req.ContractSum = strings.TrimSpace(req.ContractSum)
	req.PaymentTerms = strings.TrimSpace(req.PaymentTerms)
	req.MaterialsResponsibility = strings.TrimSpace(req.MaterialsResponsibility)
	req.StartDate = strings.TrimSpace(req.StartDate)
	req.CompletionTimeline = strings.TrimSpace(req.CompletionTimeline)
	req.ScopeSummary = strings.TrimSpace(req.ScopeSummary)
	req.SpecialNotes = strings.TrimSpace(req.SpecialNotes)

	if req.ClientName == "" || req.ServiceCategory == "" || req.SiteLocation == "" || req.ScopeSummary == "" {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(ContractDraftResponse{Success: false, Message: "Client name, service category, site location, and scope summary are required."})
		return
	}
	if len(req.ClientName) > 200 || len(req.ScopeSummary) > 8000 || len(req.SpecialNotes) > 4000 {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(ContractDraftResponse{Success: false, Message: "One or more fields exceed the maximum length."})
		return
	}

	draft, model, err := draftContractWithGemini(req)
	if err != nil {
		log.Printf("[GEMINI DRAFT ERROR] %v", err)
		status := http.StatusBadGateway
		msg := "Unable to generate contract draft right now. Please check your Gemini API configuration."
		if strings.Contains(err.Error(), "GEMINI_API_KEY is not configured") {
			status = http.StatusServiceUnavailable
			msg = "GEMINI_API_KEY is not configured on the server."
		}
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(ContractDraftResponse{Success: false, Message: msg})
		return
	}

	json.NewEncoder(w).Encode(ContractDraftResponse{
		Success: true,
		Draft:   draft,
		Model:   model,
	})
}

func handleAdminModifyDraft(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")

	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		json.NewEncoder(w).Encode(ModifyDraftResponse{Success: false, Message: "Method not allowed"})
		return
	}
	if !requireAdminAuth(w, r) {
		return
	}

	contentType := r.Header.Get("Content-Type")
	if contentType == "" || !strings.HasPrefix(strings.ToLower(strings.TrimSpace(contentType)), "application/json") {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		json.NewEncoder(w).Encode(ModifyDraftResponse{Success: false, Message: "Content-Type must be application/json."})
		return
	}

	body := http.MaxBytesReader(w, r.Body, 1024*1024)
	defer body.Close()

	var req ModifyDraftRequest
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(ModifyDraftResponse{Success: false, Message: "Invalid modify request payload."})
		return
	}

	req.Draft = strings.TrimSpace(req.Draft)
	req.SelectedText = strings.TrimSpace(req.SelectedText)
	req.Instruction = strings.TrimSpace(req.Instruction)

	if req.Draft == "" || req.SelectedText == "" || req.Instruction == "" {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(ModifyDraftResponse{Success: false, Message: "Draft, selected text, and instruction are all required."})
		return
	}
	if !strings.Contains(req.Draft, req.SelectedText) {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(ModifyDraftResponse{Success: false, Message: "Selected text was not found in the draft."})
		return
	}

	modified, model, err := modifyDraftWithGemini(req.Draft, req.SelectedText, req.Instruction)
	if err != nil {
		log.Printf("[GEMINI MODIFY ERROR] %v", err)
		status := http.StatusBadGateway
		msg := "Unable to modify draft right now. Please check your Gemini API configuration."
		if strings.Contains(err.Error(), "GEMINI_API_KEY is not configured") {
			status = http.StatusServiceUnavailable
			msg = "GEMINI_API_KEY is not configured on the server."
		}
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(ModifyDraftResponse{Success: false, Message: msg})
		return
	}

	json.NewEncoder(w).Encode(ModifyDraftResponse{
		Success: true,
		Draft:   modified,
		Model:   model,
	})
}

func handleAdminChat(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")

	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		json.NewEncoder(w).Encode(ChatResponse{Success: false, Message: "Method not allowed"})
		return
	}
	if !requireAdminAuth(w, r) {
		return
	}

	contentType := r.Header.Get("Content-Type")
	if contentType == "" || !strings.HasPrefix(strings.ToLower(strings.TrimSpace(contentType)), "application/json") {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		json.NewEncoder(w).Encode(ChatResponse{Success: false, Message: "Content-Type must be application/json."})
		return
	}

	body := http.MaxBytesReader(w, r.Body, 1024*1024)
	defer body.Close()

	var req ChatRequest
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(ChatResponse{Success: false, Message: "Invalid chat request payload."})
		return
	}

	req.Message = strings.TrimSpace(req.Message)
	req.Draft = strings.TrimSpace(req.Draft)

	if req.Message == "" {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(ChatResponse{Success: false, Message: "Message is required."})
		return
	}

	reply, model, err := chatWithGemini(req.Message, req.Draft)
	if err != nil {
		log.Printf("[GEMINI CHAT ERROR] %v", err)
		status := http.StatusBadGateway
		msg := "Unable to chat with AI right now. Please check your Gemini API configuration."
		if strings.Contains(err.Error(), "GEMINI_API_KEY is not configured") {
			status = http.StatusServiceUnavailable
			msg = "GEMINI_API_KEY is not configured on the server."
		}
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(ChatResponse{Success: false, Message: msg})
		return
	}

	json.NewEncoder(w).Encode(ChatResponse{
		Success: true,
		Reply:   reply,
		Model:   model,
	})
}

func chatWithGemini(message, draft string) (string, string, error) {
	apiKey := strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
	if apiKey == "" {
		return "", "", errors.New("GEMINI_API_KEY is not configured")
	}

	model := strings.TrimSpace(os.Getenv("GEMINI_MODEL"))
	if model == "" {
		model = DefaultGeminiModel
	}

	prompt := `You are THE PEN, the AI assistant for THE BEAUTIFUL PEN INTEGRATED SERVICES LIMITED contract drafter. Always introduce yourself as "THE PEN" and refer to yourself by that name. The user is reviewing a contract draft and wants to chat with you about it.

You can:
- Answer questions about the contract
- Suggest changes to specific clauses
- Explain legal or commercial terms in plain English
- Help rewrite or improve sections

If the user asks you to make a change, provide the revised text clearly. Do NOT return the full contract unless asked — just answer the question or provide the specific section being discussed.

CONTRACT DRAFT (for context):
` + draft + `

USER MESSAGE:
` + message + `

Reply in a helpful, conversational tone. Keep it concise. Always sign off as "— THE PEN".`

	return callGeminiAPI(prompt)
}

func buildContractPrompts(req ContractDraftRequest) (string, string) {
	docLabel := "Building Construction & Technical Services Contract"
	switch req.DocumentType {
	case "technical_service_agreement":
		docLabel = "Technical / Specialist Services Agreement (Electrical, Roofing, Fencing, or Supervision)"
	case "preliminary_proposal":
		docLabel = "Preliminary Project Proposal & Scope Confirmation Memorandum"
	}

	orTBC := func(val string) string {
		if val == "" {
			return "[TO BE CONFIRMED]"
		}
		return val
	}

	systemPrompt := `You are a legal and commercial contract drafting assistant for THE BEAUTIFUL PEN INTEGRATED SERVICES LIMITED (RC 9748193, incorporated 6 August 2026 under CAMA 2020, Nigeria), led by Founder & CEO Uthman Baba Mohammed (Phone: 08133059431, Email: muthman465@gmail.com).

Your task is to prepare a well-structured, plain-English Nigerian ` + docLabel + ` in clean Markdown for review by the CEO, the Client, and Nigerian legal counsel.

STRICT RULES:
1. Begin with a clear notice: "DRAFT FOR CEO & LEGAL REVIEW — NOT BINDING UNTIL SIGNED BY BOTH PARTIES".
2. NEVER invent missing facts, prices, dates, plot numbers, BOQ items, ID numbers, or legal addresses. Where a field is marked [TO BE CONFIRMED] or omitted, keep [TO BE CONFIRMED] clearly in brackets.
3. Do NOT treat any preliminary website range as a binding contract sum unless explicitly stated as the confirmed contract sum.
4. Include these essential sections for Nigerian construction/technical agreements:
   - Agreement Title & Execution Date ([TO BE CONFIRMED])
   - The Parties (Contractor: THE BEAUTIFUL PEN INTEGRATED SERVICES LIMITED, RC 9748193, represented by Uthman Baba Mohammed; and Client details)
   - Recitals / Background
   - Scope of Works & Specifications (referencing drawings/BOQ as Schedule A where applicable)
   - Contract Sum & Payment Milestones (clear stage payments, bank transfer / receipt terms)
   - Materials, Workmanship & Quality Control (stating materials responsibility clearly)
   - Project Timeline, Site Access & Client Obligations
   - Variations / Change Orders (must be documented and agreed in writing with cost/time impact before execution)
   - Material Price Fluctuation & Force Majeure (practical Nigerian construction safeguard)
   - Supervision, Inspection & Handover
   - Defects Liability / Snagging Period ([TO BE CONFIRMED] if not specified)
   - Termination & Dispute Resolution (amicable negotiation first, then mediation/arbitration or Courts of the Federal Republic of Nigeria)
   - Signature Blocks (for Contractor, Client, and Witnesses)
5. Keep the tone formal, fair, clear, and transparent.`

	userPrompt := fmt.Sprintf(`Please draft a %s using ONLY these verified inputs:

- Client Full / Legal Name: %s
- Client Phone: %s
- Client Email: %s
- Client Address: %s
- Service / Project Category: %s
- Project Site Location: %s
- Confirmed Contract Sum: %s
- Payment Schedule / Milestones: %s
- Materials Responsibility: %s
- Proposed Start Date: %s
- Expected Completion Timeline: %s
- Scope of Works / Client Enquiry Details:
%s

- Additional Terms / Special Notes:
%s`,
		docLabel,
		req.ClientName,
		orTBC(req.ClientPhone),
		orTBC(req.ClientEmail),
		orTBC(req.ClientAddress),
		req.ServiceCategory,
		req.SiteLocation,
		orTBC(req.ContractSum),
		orTBC(req.PaymentTerms),
		orTBC(req.MaterialsResponsibility),
		orTBC(req.StartDate),
		orTBC(req.CompletionTimeline),
		req.ScopeSummary,
		orTBC(req.SpecialNotes),
	)

	return systemPrompt, userPrompt
}

func draftContractWithGemini(req ContractDraftRequest) (string, string, error) {
	systemPrompt, userPrompt := buildContractPrompts(req)
	fullPrompt := systemPrompt + "\n\n" + userPrompt
	return callGeminiAPI(fullPrompt)
}

func modifyDraftWithGemini(draft, selectedText, instruction string) (string, string, error) {
	prompt := `You are a contract editing assistant. You are given a full contract draft and a specific section the user wants changed, plus an editing instruction.

TASK: Rewrite ONLY the selected section according to the instruction. Return ONLY the modified section text — do not return the full contract, do not add explanations, do not add markdown code fences, do not say "Here is the revised section". Just return the replacement text.

FULL CONTRACT DRAFT:
` + draft + `

SELECTED SECTION TO REPLACE:
` + selectedText + `

EDITING INSTRUCTION:
` + instruction + `

Return only the rewritten selected section.`
	return callGeminiAPI(prompt)
}

func callGeminiAPI(fullPrompt string) (string, string, error) {
	apiKey := strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
	if apiKey == "" {
		return "", "", errors.New("GEMINI_API_KEY is not configured")
	}

	model := strings.TrimSpace(os.Getenv("GEMINI_MODEL"))
	if model == "" {
		model = DefaultGeminiModel
	}

	payload := struct {
		Contents []struct {
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"contents"`
		GenerationConfig struct {
			Temperature float64 `json:"temperature"`
		} `json:"generationConfig"`
	}{
		Contents: []struct {
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		}{
			{
				Parts: []struct {
					Text string `json:"text"`
				}{
					{Text: fullPrompt},
				},
			},
		},
	}
	payload.GenerationConfig.Temperature = 0.2

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return "", "", fmt.Errorf("encode Gemini request: %w", err)
	}

	endpoint := fmt.Sprintf("%s/%s:generateContent", strings.TrimRight(geminiEndpointBase, "/"), url.PathEscape(model))
	httpReq, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", "", fmt.Errorf("create Gemini request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-goog-api-key", apiKey)

	client := &http.Client{Timeout: 50 * time.Second}
	resp, err := client.Do(httpReq)
	if err != nil {
		return "", "", fmt.Errorf("call Gemini API: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return "", "", fmt.Errorf("read Gemini response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", fmt.Errorf("Gemini API returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}

	var parsed struct {
		ModelVersion string `json:"modelVersion"`
		Candidates   []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", "", fmt.Errorf("decode Gemini response: %w", err)
	}
	if len(parsed.Candidates) == 0 || len(parsed.Candidates[0].Content.Parts) == 0 {
		return "", "", errors.New("Gemini API returned an empty response")
	}

	var draftParts []string
	for _, part := range parsed.Candidates[0].Content.Parts {
		if text := strings.TrimSpace(part.Text); text != "" {
			draftParts = append(draftParts, text)
		}
	}
	result := strings.Join(draftParts, "\n\n")
	if result == "" {
		return "", "", errors.New("Gemini API returned an empty response")
	}

	usedModel := parsed.ModelVersion
	if usedModel == "" {
		usedModel = model
	}
	return result, usedModel, nil
}

func saveSubmission(req ContactRequest) error {
	return saveSubmissionToDir(projectFile("backend", "data"), req)
}

func saveSubmissionToDir(dataDirectory string, req ContactRequest) error {
	submissionMutex.Lock()
	defer submissionMutex.Unlock()

	if err := os.MkdirAll(dataDirectory, 0700); err != nil {
		return err
	}

	file, err := os.OpenFile(filepath.Join(dataDirectory, "submissions.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer file.Close()

	record := SubmissionRecord{time.Now().UTC(), req}

	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	_, err = file.Write(append(data, '\n'))
	if err != nil {
		return err
	}
	return file.Sync()
}

func loadSubmissionsFromDir(dataDirectory string, limit int) ([]SubmissionRecord, error) {
	submissionMutex.Lock()
	defer submissionMutex.Unlock()

	data, err := os.ReadFile(filepath.Join(dataDirectory, "submissions.jsonl"))
	if os.IsNotExist(err) {
		return []SubmissionRecord{}, nil
	}
	if err != nil {
		return nil, err
	}

	var all []SubmissionRecord
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var rec SubmissionRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			continue
		}
		all = append(all, rec)
	}

	// Return newest first.
	for i, j := 0, len(all)-1; i < j; i, j = i+1, j-1 {
		all[i], all[j] = all[j], all[i]
	}
	if limit > 0 && len(all) > limit {
		all = all[:limit]
	}
	return all, nil
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	directIP := "unknown"
	if err == nil && host != "" {
		directIP = host
	} else if r.RemoteAddr != "" {
		directIP = r.RemoteAddr
	}

	// Only trust forwarded headers when the direct connection appears to come
	// from a private/local address, i.e. we are behind a reverse proxy.
	// Accepting X-Forwarded-For from an untrusted direct client allows IP
	// spoofing and rate-limiter evasion.
	behindProxy := false
	if parsed := net.ParseIP(directIP); parsed != nil {
		if parsed.IsLoopback() || parsed.IsPrivate() {
			behindProxy = true
		}
	}

	if behindProxy {
		if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
			first, _, _ := strings.Cut(forwarded, ",")
			if parsed := net.ParseIP(strings.TrimSpace(first)); parsed != nil {
				return parsed.String()
			}
		}
		if realIP := strings.TrimSpace(r.Header.Get("X-Real-IP")); realIP != "" {
			if parsed := net.ParseIP(realIP); parsed != nil {
				return parsed.String()
			}
		}
	}

	return directIP
}

func serveStaticFile(fileName, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", "public, max-age=3600")
		http.ServeFile(w, r, projectFile(fileName))
	}
}

func loadEnvironment(fileName string) error {
	data, err := os.ReadFile(fileName)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read environment file: %w", err)
	}

	loaded := 0
	for index, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, found := strings.Cut(line, "=")
		if !found {
			return fmt.Errorf("invalid environment entry at line %d", index+1)
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if len(value) >= 2 && ((value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'')) {
			value = value[1 : len(value)-1]
		}
		if key == "" {
			return fmt.Errorf("empty environment key at line %d", index+1)
		}
		if os.Getenv(key) == "" {
			if err := os.Setenv(key, value); err != nil {
				return fmt.Errorf("set environment variable %s: %w", key, err)
			}
			loaded++
		}
	}

	if loaded > 0 {
		log.Printf("[CONFIG] Loaded %d environment values", loaded)
	}
	return nil
}

func projectFile(parts ...string) string {
	root, err := os.Getwd()
	if err != nil {
		root = "."
	}
	if filepath.Base(root) == "backend" {
		root = filepath.Dir(root)
	}
	all := append([]string{root}, parts...)
	return filepath.Join(all...)
}
