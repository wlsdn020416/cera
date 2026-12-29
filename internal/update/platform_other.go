//go:build !darwin && !windows

package update

import (
	"context"
	"errors"
)

const stagePrefix = ".cera-update-"

var errUnsupported = errors.New("이 운영체제에서는 자동 설치를 지원하지 않습니다")

type unsupported struct{}

func newPlatform() platform { return unsupported{} }

func (unsupported) target(string) (string, error)               { return "", errUnsupported }
func (unsupported) prepare(context.Context, *Job, string) error { return errUnsupported }
func (unsupported) helper(Job, string) (string, error)          { return "", errUnsupported }
func (unsupported) apply(context.Context, Job) error            { return errUnsupported }
func (unsupported) restore(context.Context, Job) error          { return nil }
func (unsupported) restoreLater(Job) error                      { return errUnsupported }
func (unsupported) cancelRestore()                              {}
func (unsupported) installed(context.Context, Job) error        { return errUnsupported }
func (unsupported) launch(Job) (<-chan struct{}, func(), error) { return nil, nil, errUnsupported }
