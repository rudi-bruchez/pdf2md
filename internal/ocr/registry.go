package ocr

import (
	"fmt"
	"sort"
	"strings"
)

var registry = map[string]func(Config) (Backend, error){}

// Register enregistre une fabrique de backend sous un nom. Appelé depuis les
// init() des implémentations.
func Register(name string, factory func(Config) (Backend, error)) {
	registry[name] = factory
}

// New construit le backend nommé. Erreur claire si le nom est inconnu.
func New(name string, cfg Config) (Backend, error) {
	factory, ok := registry[name]
	if !ok {
		names := make([]string, 0, len(registry))
		for n := range registry {
			names = append(names, n)
		}
		sort.Strings(names)
		return nil, fmt.Errorf("backend OCR inconnu %q (disponibles : %s)", name, strings.Join(names, ", "))
	}
	return factory(cfg)
}
