package coreproc

import "testing"

func TestNormalizeHost(t *testing.T) {
	valid := map[string]string{
		"envk.example.com":              "envk.example.com",
		"  envk.example.com:8443  ":     "envk.example.com:8443",
		"https://envk.example.com":      "envk.example.com",
		"https://envk.example.com:8443": "envk.example.com:8443",
		"localhost:3000":                "localhost:3000",
		"127.0.0.1:3309":                "127.0.0.1:3309",
	}
	for in, want := range valid {
		got, err := NormalizeHost(in)
		if err != nil {
			t.Fatalf("NormalizeHost(%q): %v", in, err)
		}
		if got != want {
			t.Fatalf("NormalizeHost(%q) = %q, want %q", in, got, want)
		}
	}

	invalid := []string{
		"",
		"   ",
		"http://envk.example.com",
		"envk.example.com/action",
		"envk.example.com?x=1",
		"envk.example.com#frag",
		"user:pass@envk.example.com",
		"envk example.com",
		":8443",
		"envk.example.com:",
	}
	for _, in := range invalid {
		if got, err := NormalizeHost(in); err == nil {
			t.Fatalf("NormalizeHost(%q) = %q, want error", in, got)
		}
	}
}
