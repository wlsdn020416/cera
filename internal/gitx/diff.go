package gitx

import (
	"context"
	"strings"
	"unicode/utf8"
)

type Commit struct{ SHA, Subject string }

func nulList(out string) []string {
	if out == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
}

func (r *Repo) Commits(ctx context.Context, base, branch string) ([]Commit, error) {
	out, err := git(ctx, r.Root, "log", "--reverse", "-z", "--format=%H%x00%s", "--end-of-options", base+".."+branch, "--")
	if err != nil {
		return nil, err
	}
	var commits []Commit
	fields := nulList(out)
	for len(fields) >= 2 {
		commits = append(commits, Commit{SHA: fields[0], Subject: fields[1]})
		fields = fields[2:]
	}
	return commits, nil
}

func (r *Repo) ChangedFiles(ctx context.Context, base, branch string) ([]string, error) {
	out, err := git(ctx, r.Root, "diff", "--name-only", "--no-renames", "-z", "--end-of-options", base+"..."+branch, "--")
	if err != nil {
		return nil, err
	}
	return nulList(out), nil
}

func (r *Repo) DiffStat(ctx context.Context, base, branch string) (string, error) {
	return git(ctx, r.Root, "diff", "--stat", "--no-color", "--end-of-options", base+"..."+branch, "--")
}

// 큰 diff도 한도까지만 메모리에 보관하고 나머지는 버린다.
type diffBuffer struct {
	buf       strings.Builder
	maxBytes  int
	truncated bool
}

func (b *diffBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if left := b.maxBytes - b.buf.Len(); left < n {
		p = p[:left]
		b.truncated = true
	}
	b.buf.Write(p)
	return n, nil
}

func (r *Repo) Diff(ctx context.Context, base, branch string, maxBytes int) (string, bool, error) {
	out := diffBuffer{maxBytes: max(0, maxBytes)}
	err := run(ctx, r.Root, &out, "diff", "--no-color", "--no-ext-diff", "--end-of-options", base+"..."+branch, "--")
	if err != nil {
		return "", false, err
	}
	diff := out.buf.String()
	if out.truncated {
		// 바이트 한도가 한글 문자 중간에 걸리면 불완전한 문자만 제외한다.
		for i := len(diff) - 1; i >= 0 && i >= len(diff)-utf8.UTFMax; i-- {
			if utf8.RuneStart(diff[i]) {
				if !utf8.FullRuneInString(diff[i:]) {
					diff = diff[:i]
				}
				break
			}
		}
	}
	return diff, out.truncated, nil
}
