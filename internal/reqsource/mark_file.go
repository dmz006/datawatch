package reqsource

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/dmz006/datawatch/internal/secfile"
)

type StartMarkFiles struct {
	Dir, Mark, Enabled string
}

func (f StartMarkFiles) EnabledBefore() (bool, error) {
	_, err := os.Stat(filepath.Join(f.Dir, f.Enabled))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (f StartMarkFiles) Load(v any) (found bool, err error) {
	data, err := os.ReadFile(filepath.Join(f.Dir, f.Mark))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return false, err
	}
	return true, nil
}

func (f StartMarkFiles) Save(v any) error {
	if err := os.MkdirAll(f.Dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	// Write the mark before the enabled record: a stop in between
	// must read as a usable first pass, never as a lost mark.
	if err := secfile.WriteFileDurable(filepath.Join(f.Dir, f.Mark), data, 0o600, nil); err != nil {
		return err
	}
	return secfile.WriteFileDurable(filepath.Join(f.Dir, f.Enabled), nil, 0o600, nil)
}

type SourceMarkFile struct {
	files StartMarkFiles
}

func NewSourceMarkFile(dir string) *SourceMarkFile {
	return &SourceMarkFile{StartMarkFiles{Dir: dir, Mark: "sources_start_mark.json", Enabled: "sources_enabled"}}
}

var _ SourceMarkStore = (*SourceMarkFile)(nil)

func (m *SourceMarkFile) EnabledBefore() (bool, error) { return m.files.EnabledBefore() }

func (m *SourceMarkFile) Load() (mark SourceMark, found bool, err error) {
	found, err = m.files.Load(&mark)
	if err != nil || !found {
		return SourceMark{}, false, err
	}
	if mark.Sources == nil {
		return SourceMark{}, false, fmt.Errorf("reqsource: start mark has no sources")
	}
	return mark, true, nil
}

func (m *SourceMarkFile) Save(mark SourceMark) error { return m.files.Save(mark) }
