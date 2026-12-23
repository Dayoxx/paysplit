package paysplit

import (
	"io/fs"
	"testing"
)

func TestEmbeddedFilesExist(t *testing.T) {
	for _, p := range []string{
		"web/templates/layout.html",
		"web/static/css/styles.css",
		"web/static/js/password-toggle.js",
	} {
		if _, err := fs.Stat(Files, p); err != nil {
			t.Errorf("%s is not embedded: %v", p, err)
		}
	}
}
