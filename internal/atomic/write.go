// Package atomic écrit des fichiers de façon atomique : un fichier temporaire
// dans le même répertoire, puis un rename final.
package atomic

import (
	"fmt"
	"os"
	"path/filepath"
)

// WriteFile écrit data dans path de façon atomique. Le fichier temporaire est
// créé dans le même répertoire que path pour que le rename reste sur le même
// système de fichiers.
func WriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".pdf2md-*.tmp")
	if err != nil {
		return fmt.Errorf("fichier temporaire dans %s : %w", dir, err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op si le rename a réussi

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("écriture de %s : %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("fermeture de %s : %w", tmpName, err)
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		return fmt.Errorf("chmod de %s : %w", tmpName, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("rename vers %s : %w", path, err)
	}
	return nil
}
