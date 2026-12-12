package netguard

import "testing"

func TestCheckURL(t *testing.T) {
	for _, bad := range []string{"http://169.254.169.254/latest", "http://[fe80::1]:80", "http://metadata.google.internal", "http://0.0.0.0:8188", "http://[fd00:ec2::254]", "http://100.100.100.200"} {
		if CheckURL(bad) == nil {
			t.Errorf("%s allowed", bad)
		}
	}
	for _, ok := range []string{"http://192.168.1.20:7860", "http://127.0.0.1:11434", "https://api.anthropic.com", "http://comfy.lan:8188", "http://[::1]:8000"} {
		if err := CheckURL(ok); err != nil {
			t.Errorf("%s refused: %v", ok, err)
		}
	}
}
