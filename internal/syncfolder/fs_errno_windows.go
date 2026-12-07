//go:build windows

package syncfolder

import (
	"errors"
	"syscall"
)

const (
	winErrInvalidFunction  syscall.Errno = 1
	winErrCRC              syscall.Errno = 23
	winErrSharingViolation syscall.Errno = 32
	winErrLockViolation    syscall.Errno = 33
	winErrNotSupported     syscall.Errno = 50
	winErrSemTimeout       syscall.Errno = 121
	winErrIODevice         syscall.Errno = 1117
)

func isPlatformIgnorableFsyncError(err error) bool {
	return errors.Is(err, syscall.EINVAL) ||
		errors.Is(err, winErrInvalidFunction) ||
		errors.Is(err, winErrNotSupported)
}

func isPlatformTransientCloudIOError(err error) bool {
	return errors.Is(err, syscall.ETIMEDOUT) ||
		errors.Is(err, syscall.EAGAIN) ||
		errors.Is(err, syscall.EBUSY) ||
		errors.Is(err, winErrCRC) ||
		errors.Is(err, winErrSharingViolation) ||
		errors.Is(err, winErrLockViolation) ||
		errors.Is(err, winErrSemTimeout) ||
		errors.Is(err, winErrIODevice)
}
