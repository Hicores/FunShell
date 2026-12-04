package portable

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestLegacyDefaultsAndConcurrentFieldUpdates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"geoipEnabled":false,"terminalFontSize":15}`), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.Get().TerminalScrollbackLines != 3000 || s.Get().Theme != "system" {
		t.Fatal("legacy defaults lost")
	}
	var group sync.WaitGroup
	for i := range 10 {
		group.Go(func() {
			var err error
			if i%2 == 0 {
				_, err = s.SaveCollapsedFolders([]string{"b", "a", "b"})
			} else {
				_, err = s.Update(func(v *Settings) { v.Theme = "dark" })
			}
			if err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	reloaded, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	value := reloaded.Get()
	if value.GeoIPEnabled || value.TerminalFontSize != 15 || value.Theme != "dark" || len(value.QuickConnectionCollapsedFolderIDs) != 2 {
		t.Fatal("concurrent update overwrote an unrelated field")
	}
	copy := s.Get()
	copy.QuickConnectionCollapsedFolderIDs[0] = "mutated"
	if s.Get().QuickConnectionCollapsedFolderIDs[0] != "a" {
		t.Fatal("Get returned mutable internal state")
	}
}

func TestInvalidSettingsDoNotReplacePersistedState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Settings){
		func(v *Settings) { v.TerminalFontFamily = "x; color:red" },
		func(v *Settings) { v.TerminalFontSize = 8 },
		func(v *Settings) { v.TerminalScrollbackLines = 50001 },
		func(v *Settings) { v.Theme = "unknown" },
		func(v *Settings) { v.ProcessSortKey = "password" },
	} {
		if _, err := s.Update(change); err == nil {
			t.Fatal("accepted invalid settings")
		}
	}
	reloaded, err := LoadSettings(path)
	if err != nil || reloaded.Get().TerminalFontSize != 13 {
		t.Fatal("invalid update changed disk state")
	}
}

func TestPortablePathsStayUnderExplicitRoot(t *testing.T) {
	root := t.TempDir()
	paths, err := At(root)
	if err != nil {
		t.Fatal(err)
	}
	if paths.Database != filepath.Join(root, "config", "funshell.db") || paths.Settings != filepath.Join(root, "config", "settings.json") {
		t.Fatal("portable layout differs from the Rust release")
	}
	for _, path := range []string{paths.Config, paths.Downloads, paths.Logs, paths.Temporary} {
		if info, err := os.Stat(path); err != nil || !info.IsDir() {
			t.Fatalf("missing directory %s", path)
		}
	}
}
