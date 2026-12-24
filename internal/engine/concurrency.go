package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

func validConcurrency(n int) bool { return n >= 1 && n <= 4 }

// SetConcurrency는 설정을 먼저 저장하고 다음 배정부터 한도를 적용한다.
func (e *Engine) SetConcurrency(n int) error {
	if !validConcurrency(n) {
		return errors.New("동시 작업 수는 1부터 4까지의 정수여야 합니다")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := saveConcurrency(e.ceraDir("config.json"), n); err != nil {
		return fmt.Errorf("동시 작업 수를 저장하지 못했습니다: %w", err)
	}
	e.cfg.Concurrency = n
	e.Kick()
	return nil
}

func saveConcurrency(path string, n int) error {
	// 엔진이 모르는 설정과 큰 정수도 원래 값 그대로 남긴다.
	fields := map[string]json.RawMessage{}
	b, err := os.ReadFile(path)
	if err == nil {
		if json.Unmarshal(b, &fields) != nil || fields == nil {
			return errors.New(".cera/config.json의 형식이 올바르지 않습니다")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	fields["concurrency"] = json.RawMessage(strconv.Itoa(n))
	b, err = json.MarshalIndent(fields, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".config-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(append(b, '\n'))
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
