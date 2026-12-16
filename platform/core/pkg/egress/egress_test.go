package egress

import "testing"

func TestValidateURLAllowsHTTPSAndLoopbackHTTP(t *testing.T) {
	for _, in := range []string{
		"https://api.atlas-beta.worldlabs.ai",
		"https://api.openai.com/v1/",
		"http://127.0.0.1:8080/v1",
		"http://localhost:1234",
		"http://[::1]:8200",
	} {
		if _, err := ValidateURL(in); err != nil {
			t.Errorf("valid URL %q refused: %v", in, err)
		}
	}
}

func TestValidateURLRefusesPlaintextRemoteAndSmuggling(t *testing.T) {
	for _, in := range []string{
		"http://api.openai.com/v1",
		"http://10.0.0.5:8080",
		"ftp://example.com",
		"https://user:pass@example.com",
		"https://example.com/?leak=1",
		"https://example.com/#frag",
		"",
		"not a url",
	} {
		if got, err := ValidateURL(in); err == nil {
			t.Errorf("URL %q must refuse, got %q", in, got)
		}
	}
}
