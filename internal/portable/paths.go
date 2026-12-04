package portable

import (
	"os"
	"path/filepath"
)

type Paths struct {
	Root      string `json:"root"`
	Config    string `json:"config"`
	Database  string `json:"database"`
	Settings  string `json:"settings"`
	Downloads string `json:"downloads"`
	Logs      string `json:"logs"`
	Temporary string `json:"temporary"`
}

// Discover deliberately ignores the working directory and WebView storage.
func Discover() (Paths, error) {
	executable, err := os.Executable()
	if err != nil {
		return Paths{}, err
	}
	return At(filepath.Dir(executable))
}

func At(root string) (Paths, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return Paths{}, err
	}
	p := Paths{Root: root, Config: filepath.Join(root, "config"), Downloads: filepath.Join(root, "downloads"), Logs: filepath.Join(root, "logs"), Temporary: filepath.Join(root, "temp")}
	p.Database = filepath.Join(p.Config, "funshell.db")
	p.Settings = filepath.Join(p.Config, "settings.json")
	for _, directory := range []string{p.Config, p.Downloads, p.Logs, p.Temporary} {
		if err := os.MkdirAll(directory, 0700); err != nil {
			return Paths{}, err
		}
	}
	return p, nil
}
