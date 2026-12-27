//go:build (linux || darwin || freebsd || netbsd || openbsd || solaris || dragonfly) && !appengine
// +build linux darwin freebsd netbsd openbsd solaris dragonfly
// +build !appengine

package termutil

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

var (
	tty *os.File

	unlockSignals = []os.Signal{
		os.Interrupt, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGKILL,
	}
	oldState       syscall.Termios
	echoStateSaved bool // oldState holds terminal settings we changed
)

type window struct {
	Row    uint16
	Col    uint16
	Xpixel uint16
	Ypixel uint16
}

func init() {
	var err error
	tty, err = os.Open("/dev/tty")
	if err != nil {
		tty = os.Stdin
	}
}

// TerminalWidth returns width of the terminal.
func TerminalWidth() (int, error) {
	_, c, err := TerminalSize()
	return c, err
}

// TerminalSize returns size of the terminal.
func TerminalSize() (rows, cols int, err error) {
	w := new(window)
	res, _, err := syscall.Syscall(sysIoctl,
		tty.Fd(),
		uintptr(syscall.TIOCGWINSZ),
		uintptr(unsafe.Pointer(w)),
	)
	if int(res) == -1 {
		return 0, 0, err
	}
	return int(w.Row), int(w.Col), nil
}

// foreground reports whether the current process is in the foreground
// process group of the terminal behind fd. Only the foreground process
// group may change terminal settings: tcsetattr from a background process
// group raises SIGTTOU, whose default action stops the process.
func foreground(fd int) bool {
	pgrp, err := unix.IoctlGetInt(fd, unix.TIOCGPGRP)
	if err != nil {
		return false
	}
	pgid, err := unix.Getpgid(0)
	if err != nil {
		return false
	}
	return pgrp == pgid
}

func lockEcho() error {
	fd := tty.Fd()
	if !foreground(int(fd)) {
		return nil
	}

	if _, _, err := syscall.Syscall(sysIoctl, fd, ioctlReadTermios, uintptr(unsafe.Pointer(&oldState))); err != 0 {
		return fmt.Errorf("error when puts the terminal connected to the given file descriptor: %w", err)
	}

	newState := oldState
	newState.Lflag &^= syscall.ECHO
	newState.Lflag |= syscall.ICANON | syscall.ISIG
	newState.Iflag |= syscall.ICRNL
	if _, _, e := syscall.Syscall(sysIoctl, fd, ioctlWriteTermios, uintptr(unsafe.Pointer(&newState))); e != 0 {
		return fmt.Errorf("error update terminal settings: %w", e)
	}
	echoStateSaved = true
	return nil
}

func unlockEcho() error {
	if !echoStateSaved {
		return nil
	}
	echoStateSaved = false
	fd := tty.Fd()
	if _, _, err := syscall.Syscall(sysIoctl, fd, ioctlWriteTermios, uintptr(unsafe.Pointer(&oldState))); err != 0 {
		return fmt.Errorf("error restores the terminal connected to the given file descriptor: %w", err)
	}
	return nil
}
