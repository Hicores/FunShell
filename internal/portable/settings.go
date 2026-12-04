package portable

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"
)

type Settings struct {
	GeoIPEnabled                      bool     `json:"geoipEnabled"`
	ConfirmCloseActiveSessions        bool     `json:"confirmCloseActiveSessions"`
	TerminalFontFamily                string   `json:"terminalFontFamily"`
	TerminalFontSize                  int      `json:"terminalFontSize"`
	TerminalScrollbackLines           int      `json:"terminalScrollbackLines"`
	QuickConnectionCollapsedFolderIDs []string `json:"quickConnectionCollapsedFolderIds"`
	ProcessSortKey                    string   `json:"processSortKey"`
	ProcessSortDirection              string   `json:"processSortDirection"`
	Theme                             string   `json:"theme"`
}

func DefaultSettings() Settings {
	return Settings{true, true, `"Cascadia Mono", Consolas, "Microsoft YaHei UI", monospace`, 13, 3000, []string{}, "pid", "asc", "system"}
}

type SettingsStore struct {
	mu    sync.RWMutex
	path  string
	value Settings
}

func LoadSettings(path string) (*SettingsStore, error) {
	s := &SettingsStore{path: path, value: DefaultSettings()}
	data, err := os.ReadFile(path)
	if err == nil {
		if err := json.Unmarshal(data, &s.value); err != nil {
			return nil, fmt.Errorf("设置文件格式错误 %s: %w", path, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if s.value.QuickConnectionCollapsedFolderIDs == nil {
		s.value.QuickConnectionCollapsedFolderIDs = []string{}
	}
	if err := validateSettings(s.value); err != nil {
		return nil, err
	}
	if errors.Is(err, os.ErrNotExist) {
		if err := s.write(s.value); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func cloneSettings(value Settings) Settings {
	value.QuickConnectionCollapsedFolderIDs = append([]string{}, value.QuickConnectionCollapsedFolderIDs...)
	return value
}

func (s *SettingsStore) Get() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneSettings(s.value)
}

func (s *SettingsStore) Save(value Settings) (Settings, error) {
	return s.Update(func(current *Settings) { *current = cloneSettings(value) })
}

// Update holds one lock across read, validation, durable write, and publication.
func (s *SettingsStore) Update(change func(*Settings)) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneSettings(s.value)
	change(&next)
	if err := validateSettings(next); err != nil {
		return Settings{}, err
	}
	if err := s.write(next); err != nil {
		return Settings{}, err
	}
	s.value = cloneSettings(next)
	return cloneSettings(next), nil
}

func (s *SettingsStore) SaveCollapsedFolders(ids []string) (Settings, error) {
	ids = append([]string{}, ids...)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	return s.Update(func(v *Settings) { v.QuickConnectionCollapsedFolderIDs = ids })
}

func (s *SettingsStore) write(value Settings) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(s.path), ".settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), s.path)
}

func validateSettings(v Settings) error {
	if strings.TrimSpace(v.TerminalFontFamily) == "" || len(v.TerminalFontFamily) > 240 || strings.ContainsAny(v.TerminalFontFamily, "{};") || strings.ContainsFunc(v.TerminalFontFamily, unicode.IsControl) {
		return errors.New("终端字体名称无效")
	}
	if v.TerminalFontSize < 9 || v.TerminalFontSize > 32 {
		return errors.New("终端字体大小必须在 9 到 32 之间")
	}
	if v.TerminalScrollbackLines < 500 || v.TerminalScrollbackLines > 50000 {
		return errors.New("终端滚屏行数必须在 500 到 50000 之间")
	}
	if len(v.QuickConnectionCollapsedFolderIDs) > 10000 {
		return errors.New("快速连接目录折叠状态过大")
	}
	for _, id := range v.QuickConnectionCollapsedFolderIDs {
		if id == "" || len(id) > 200 || strings.ContainsFunc(id, unicode.IsControl) {
			return errors.New("快速连接目录折叠状态包含无效目录标识")
		}
	}
	if !slices.Contains([]string{"system", "light", "dark"}, v.Theme) || !slices.Contains([]string{"pid", "user", "memoryBytes", "cpuPercent", "name"}, v.ProcessSortKey) || !slices.Contains([]string{"asc", "desc"}, v.ProcessSortDirection) {
		return errors.New("设置中包含无效的主题或排序方式")
	}
	return nil
}
