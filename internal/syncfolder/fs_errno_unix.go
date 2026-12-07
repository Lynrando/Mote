//go:build !windows

package syncfolder

import (
	"errors"
	"syscall"
)

func isPlatformIgnorableFsyncError(err error) bool {
	return errors.Is(err, syscall.ENOTSUP) ||
		errors.Is(err, syscall.EOPNOTSUPP) ||
		errors.Is(err, syscall.EINVAL) ||
		errors.Is(err, syscall.ENOSYS)
}

func isPlatformTransientCloudIOError(err error) bool {
	return errors.Is(err, syscall.EIO) ||
		errors.Is(err, syscall.ETIMEDOUT) ||
		errors.Is(err, syscall.EAGAIN) ||
		errors.Is(err, syscall.EWOULDBLOCK) ||
		errors.Is(err, syscall.EBUSY)
}
