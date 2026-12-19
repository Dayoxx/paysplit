package web

import (
	"os"
	"testing"
)

func TestTemplatesParse(t *testing.T) {
	if _, err := NewRenderer(os.DirFS("../../web/templates")); err != nil {
		t.Fatalf("a template has a mistake: %v", err)
	}
}
