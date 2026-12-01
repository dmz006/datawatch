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

type SourceMarkFile struct {
	dir string
}

func NewSourceMarkFile(dir string) *SourceMarkFile {
	return &SourceMarkFile{dir: dir}
}

var _ SourceMarkStore = (*SourceMarkFile)(nil)

func (m *SourceMarkFile) EnabledBefore() (bool, error) {
	_, err := os.Stat(m.enabledPath())
	if err == nil {
		return true, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return false, err
}

func (m *SourceMarkFile) Load() (mark SourceMark, found bool, err error) {
	data, err := os.ReadFile(m.markPath())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return SourceMark{}, false, nil
		}
		return SourceMark{}, false, err
	}
	if err := json.Unmarshal(data, &mark); err != nil {
		return SourceMark{}, false, err
	}
	if mark.Sources == nil {
		return SourceMark{}, false, fmt.Errorf("reqsource: start mark has no sources")
	}
	return mark, true, nil
}

func (m *SourceMarkFile) Save(mark SourceMark) error {
	if err := os.MkdirAll(m.dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(mark)
	if err != nil {
		return err
	}
	// Write the mark before the enabled record: a stop in between
	// must read as a usable first pass, never as a lost mark.
	if err := secfile.WriteFileDurable(m.markPath(), data, 0o600, nil); err != nil {
		return err
	}
	return secfile.WriteFileDurable(m.enabledPath(), nil, 0o600, nil)
}

func (m *SourceMarkFile) markPath() string {
	return filepath.Join(m.dir, "sources_start_mark.json")
}

func (m *SourceMarkFile) enabledPath() string {
	return filepath.Join(m.dir, "sources_enabled")
}
