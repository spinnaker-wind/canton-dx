// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package sandbox

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// openRegular opens path with O_NOFOLLOW|O_NONBLOCK|O_CLOEXEC, so a
// symlink fails (ELOOP) and a FIFO cannot block, then requires a
// regular file via fstat.
func openRegular(path string) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if errors.Is(err, syscall.ENOENT) {
		return nil, os.ErrNotExist
	}
	if errors.Is(err, syscall.ELOOP) {
		return nil, fmt.Errorf("%w: symlink", errNotRegular)
	}
	if err != nil {
		return nil, err
	}
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		_ = syscall.Close(fd)
		return nil, err
	}
	if st.Mode&syscall.S_IFMT != syscall.S_IFREG {
		_ = syscall.Close(fd)
		return nil, fmt.Errorf("%w: mode %#o", errNotRegular, st.Mode&syscall.S_IFMT)
	}
	return os.NewFile(uintptr(fd), path), nil
}
