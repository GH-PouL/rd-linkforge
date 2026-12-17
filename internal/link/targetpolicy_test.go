package link

import "testing"

func TestValidatePublicTarget(t *testing.T) {
	tests := []struct {
		target string
		valid  bool
	}{
		{"https://example.com", true},
		{"https://go.dev", true},
		{"http://localhost", false},
		{"http://127.0.0.1", false},
		{"http://192.168.1.1", false},
		{"http://10.0.0.1", false},
		{"http://[::1]", false},
		{"ftp://example.com", false},
	}

	for _, tt := range tests {
		if err := ValidatePublicTarget(tt.target); (err == nil) != tt.valid {
			t.Errorf("ValidatePublicTarget(%q) = %v", tt.target, err)
		}
	}
}
