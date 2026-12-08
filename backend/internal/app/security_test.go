package app

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPasswordHashVerification(t *testing.T) {
	hash, err := hashPassword("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "argon2id$") {
		t.Fatalf("unexpected hash format %q", hash)
	}
	if !verifyPassword("correct horse battery staple", hash) {
		t.Fatal("correct password did not verify")
	}
	if verifyPassword("wrong password", hash) {
		t.Fatal("incorrect password verified")
	}
}

func TestTokenSignatureClaimsAndExpiry(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	token, err := signToken("user-id", []byte("a-secret-at-least-thirty-two-bytes-long"), now)
	if err != nil {
		t.Fatal(err)
	}
	id, err := verifyToken(token, []byte("a-secret-at-least-thirty-two-bytes-long"), now.Add(time.Minute))
	if err != nil || id != "user-id" {
		t.Fatalf("valid token rejected: id=%q err=%v", id, err)
	}
	if _, err := verifyToken(token, []byte("different-secret-with-at-least-32-bytes"), now); err == nil {
		t.Fatal("token with wrong secret verified")
	}
	if _, err := verifyToken(token, []byte("a-secret-at-least-thirty-two-bytes-long"), now.Add(3*time.Hour)); err == nil {
		t.Fatal("expired token verified")
	}
}

func TestUploadTypeDetection(t *testing.T) {
	tests := []struct {
		name string
		data []byte
		want string
	}{
		{name: "pdf", data: []byte("%PDF-1.7\nsample"), want: "application/pdf"},
		{name: "png", data: []byte("\x89PNG\r\n\x1a\nsample"), want: "image/png"},
		{name: "jpeg", data: []byte{0xff, 0xd8, 0xff, 0xe0}, want: "image/jpeg"},
		{name: "mp4", data: []byte("\x00\x00\x00\x18ftypisom"), want: "video/mp4"},
		{name: "text", data: []byte("not a supported file"), want: "application/octet-stream"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := detectMIME(test.data); got != test.want {
				t.Fatalf("detectMIME() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestInvalidBearerTokenIsRejectedBeforeDatabaseAccess(t *testing.T) {
	config := Config{JWTSecret: []byte("a-secret-at-least-thirty-two-bytes-long")}
	handler := NewServer(nil, config).Handler()
	response := httptest.NewRecorder()
	request := httptest.NewRequest("GET", "/api/me", nil)
	request.Header.Set("Authorization", "Bearer invalid.token.value")

	handler.ServeHTTP(response, request)
	if response.Code != 401 {
		t.Fatalf("status = %d, want 401", response.Code)
	}
	if !strings.Contains(response.Body.String(), "valid bearer token") {
		t.Fatalf("unexpected response body %q", response.Body.String())
	}
}

func TestOpenAPIDocumentAndDocsPageAreServed(t *testing.T) {
	handler := NewServer(nil, Config{}).Handler()
	for _, path := range []string{"/openapi.yaml", "/docs"} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest("GET", path, nil))
		if response.Code != 200 {
			t.Errorf("%s status = %d, want 200", path, response.Code)
		}
		if response.Body.Len() == 0 {
			t.Errorf("%s returned an empty body", path)
		}
	}
}
