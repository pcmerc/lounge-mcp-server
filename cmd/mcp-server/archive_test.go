package main

import "testing"

func TestFromArchive(t *testing.T) {
	commit := "37aa405c333e149a189a0d377e5ffdecf3df964d"
	for in, want := range map[string]string{
		"v0.69.15\n" + commit + "\n":                    "0.69.15",
		"v0.69.15-3-g37aa405\n" + commit:                "0.69.16-dev+37aa405",
		"\n" + commit:                                   "dev+37aa405", // no tag in reach
		"$Format:%(describe:tags=true)$\n$Format:%H$\n": "",            // a checkout: not filled in
		"v0.69.15; rm -rf /\n" + commit:                 "dev+37aa405",
		"junk":                                          "",
		"v1.2.3\nnot-a-commit\nextra":                   "",
	} {
		if got := fromArchive(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	// The file in the repository is still a template.
	if got := fromArchive(archiveVersion); got != "" {
		t.Errorf("the checked-in file reads as %q", got)
	}
}
