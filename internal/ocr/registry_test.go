package ocr

import (
	"context"
	"testing"
)

type stubBackend struct{}

func (stubBackend) Convert(context.Context, string, Options) (Result, error) {
	return Result{Markdown: "x", PageCount: 1}, nil
}

func TestRegistryNewKnown(t *testing.T) {
	Register("stub", func(Config) (Backend, error) { return stubBackend{}, nil })
	b, err := New("stub", Config{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, ok := b.(stubBackend); !ok {
		t.Fatalf("type inattendu %T", b)
	}
}

func TestRegistryNewUnknown(t *testing.T) {
	if _, err := New("inconnu", Config{}); err == nil {
		t.Fatal("attendu une erreur pour un backend inconnu")
	}
}
