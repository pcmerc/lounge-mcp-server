package main

import "testing"

func TestFormatVersion(t *testing.T) {
	for _, c := range []struct{ mod, rev, want string }{
		{"v0.69.2", "58ce08b103f70a30975d02b09a4774d691f1edb8", "0.69.2"},
		{"v0.69.2+dirty", "", "0.69.2+dirty"},
		{"v0.69.3-0.20261212090517-58ce08b103f7", "", "0.69.3-dev+58ce08b"},
		{"v0.69.3-0.20261212090517-58ce08b103f7+dirty", "", "0.69.3-dev+58ce08b.dirty"},
		{"v1.0.0-rc.1.0.20261212090517-58ce08b103f7", "", "1.0.0-dev+58ce08b"},
		{"v0.0.0-20261212090517-58ce08b103f7", "", "dev+58ce08b"},
		{"v0.0.0-20261212090517-58ce08b103f7+dirty", "", "dev+58ce08b.dirty"},
		{"v0.0.0-0.20261212090517-58ce08b103f7", "", "dev+58ce08b"},
		{"(devel)", "58ce08b103f70a30975d02b09a4774d691f1edb8", "dev+58ce08b"},
		{"(devel)", "", "dev"},
		{"", "", "dev"},
	} {
		if got := formatVersion(c.mod, c.rev); got != c.want {
			t.Errorf("formatVersion(%q, %q) = %q, want %q", c.mod, c.rev, got, c.want)
		}
	}
}

func TestFormatDescribe(t *testing.T) {
	for in, want := range map[string]string{
		"v0.69.2":                  "0.69.2",
		"0.70.0":                   "0.70.0",
		"v0.69.2-3-g58ce08b":       "0.69.3-dev+58ce08b",
		"v0.69.9-12-g58ce08b103f7": "0.69.10-dev+58ce08b",
	} {
		if got := formatDescribe(in); got != want {
			t.Errorf("formatDescribe(%q) = %q, want %q", in, got, want)
		}
	}
}
