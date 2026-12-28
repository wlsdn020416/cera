package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"time"
)

const backupKeep = 7

// Backup은 하루에 한 번 DB 복사본을 .cera/backups에 남긴다(최근 7개). 오늘 것이 있으면 아무것도 하지 않는다.
// VACUUM INTO는 쓰는 중에도 한 시점의 온전한 복사본을 만든다.
func (s *Store) Backup(ctx context.Context, now time.Time) error {
	dir := filepath.Join(s.Dir, "backups")
	path := filepath.Join(dir, "cera-"+now.Format("20060102")+".db")
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// 만들다 꺼져도 반쪽 파일이 오늘 백업으로 남지 않게 이름을 나중에 바꾼다.
	tmp := path + ".tmp"
	if err := os.Remove(tmp); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err := s.db.ExecContext(ctx, "VACUUM INTO ?", tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	old, err := filepath.Glob(filepath.Join(dir, "cera-????????.db"))
	if err != nil {
		return err
	}
	sort.Strings(old)
	for len(old) > backupKeep {
		if err := os.Remove(old[0]); err != nil {
			return err
		}
		old = old[1:]
	}
	return nil
}
