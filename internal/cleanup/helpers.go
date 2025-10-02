package cleanup

import "golang.org/x/sys/unix"

func TryUnmount(target string) {
	_ = unix.Unmount(target, 0)
	_ = unix.Unmount(target, unix.MNT_DETACH)
}

