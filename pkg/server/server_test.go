package server

import (
	"testing"

	"github.com/gin-gonic/gin"
)

func TestAllowedCORSOriginsIncludesLocalDevelopmentClients(t *testing.T) {
	prev := gin.Mode()
	defer gin.SetMode(prev)
	gin.SetMode(gin.TestMode)
	t.Setenv("CORS_ALLOWED_ORIGINS", "")

	origins := allowedCORSOrigins()

	for _, want := range []string{
		"http://localhost:5000",
		"http://127.0.0.1:5000",
		"http://localhost:5173",
		"http://127.0.0.1:5173",
		"http://localhost:8010",
		"http://127.0.0.1:8010",
	} {
		if !containsString(origins, want) {
			t.Fatalf("expected CORS origin %q in %v", want, origins)
		}
	}
}

func TestAllowedCORSOriginsIncludesConfiguredOrigins(t *testing.T) {
	prev := gin.Mode()
	defer gin.SetMode(prev)
	gin.SetMode(gin.TestMode)
	t.Setenv("CORS_ALLOWED_ORIGINS", "https://preview.example.com, https://staging.example.com ")

	origins := allowedCORSOrigins()

	for _, want := range []string{
		"https://preview.example.com",
		"https://staging.example.com",
	} {
		if !containsString(origins, want) {
			t.Fatalf("expected configured CORS origin %q in %v", want, origins)
		}
	}
}

func TestAllowedCORSOriginsReleaseExcludesLocalDevelopmentClients(t *testing.T) {
	prev := gin.Mode()
	defer gin.SetMode(prev)
	gin.SetMode(gin.ReleaseMode)
	t.Setenv("CORS_ALLOWED_ORIGINS", "")

	origins := allowedCORSOrigins()

	for _, want := range []string{
		"https://talesmud.io",
		"https://www.talesmud.io",
	} {
		if !containsString(origins, want) {
			t.Fatalf("expected public CORS origin %q in %v", want, origins)
		}
	}
	for _, unwanted := range []string{
		"http://localhost:5000",
		"http://127.0.0.1:5000",
		"http://localhost:5173",
		"http://127.0.0.1:5173",
		"http://localhost:8010",
		"http://127.0.0.1:8010",
	} {
		if containsString(origins, unwanted) {
			t.Fatalf("did not expect local CORS origin %q in release mode: %v", unwanted, origins)
		}
	}
}

func TestAllowedCORSOriginsReleaseIncludesConfiguredOrigins(t *testing.T) {
	prev := gin.Mode()
	defer gin.SetMode(prev)
	gin.SetMode(gin.ReleaseMode)
	t.Setenv("CORS_ALLOWED_ORIGINS", "https://preview.example.com")

	origins := allowedCORSOrigins()

	if !containsString(origins, "https://preview.example.com") {
		t.Fatalf("expected configured CORS origin in release mode: %v", origins)
	}
	if containsString(origins, "http://localhost:5173") {
		t.Fatalf("did not expect local CORS origin in release mode: %v", origins)
	}
}

func TestAdminCredentialsInsecure(t *testing.T) {
	tests := []struct {
		user, pass string
		want       bool
	}{
		{"admin", "admin", true},
		{"ops", "changeme", true},
		{"ops", "short", true},
		{"ops", "a-reasonably-long-secret", false},
	}
	for _, tt := range tests {
		if got := adminCredentialsInsecure(tt.user, tt.pass); got != tt.want {
			t.Errorf("adminCredentialsInsecure(%q,%q)=%v want %v", tt.user, tt.pass, got, tt.want)
		}
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
