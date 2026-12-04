package desktop

import (
	"path/filepath"
	"testing"
)

func TestRevealFileRejectsInvalidPathsBeforeOpeningExplorer(t *testing.T) {
	for _, path := range []string{"", "relative.txt", "C:\\invalid\x00path", filepath.Join(t.TempDir(), "missing.txt")} {
		if err := RevealFile(path); err == nil {
			t.Fatal("invalid local path accepted")
		}
	}
}
