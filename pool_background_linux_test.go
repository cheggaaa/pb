//go:build linux

package pb

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

const pgrpTestRoleEnv = "PB_PGRP_TEST_ROLE"

// TestPoolFromBackgroundProcessGroup checks that starting and stopping a
// pool from a process in a background process group does not block.
// Changing terminal settings (tcsetattr) from a background process group
// raises SIGTTOU, whose default action stops the process.
func TestPoolFromBackgroundProcessGroup(t *testing.T) {
	switch os.Getenv(pgrpTestRoleEnv) {
	case "leader":
		runPgrpTestLeader(t)
		return
	case "worker":
		pool := NewPool(&ProgressBar{})
		if err := pool.Start(); err != nil {
			t.Fatalf("pool.Start: %v", err)
		}
		if err := pool.Stop(); err != nil {
			t.Fatalf("pool.Stop: %v", err)
		}
		return
	}

	master, slave, err := openTestPTY()
	if err != nil {
		t.Skipf("pty not available: %v", err)
	}
	defer master.Close()
	defer slave.Close()
	go io.Copy(io.Discard, master)

	cmd := exec.Command(os.Args[0], "-test.run=^TestPoolFromBackgroundProcessGroup$")
	cmd.Env = pgrpTestEnv("leader")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start leader: %v", err)
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("pool start/stop failed: %v", err)
		}
	case <-time.After(30 * time.Second):
		cmd.Process.Kill()
		t.Fatal("pool start/stop hung in a background process group")
	}
}

// runPgrpTestLeader runs in a session whose controlling terminal is the test
// pty. It starts the worker in a new (background) process group of the same
// session.
func runPgrpTestLeader(t *testing.T) {
	// The leader is in the foreground process group of the pty, so lockEcho
	// must still disable echo and unlockEcho must restore it.
	before, err := unix.IoctlGetTermios(int(tty.Fd()), ioctlReadTermios)
	if err != nil {
		t.Fatalf("read termios: %v", err)
	}
	shutdownCh, err := lockEcho()
	if err != nil {
		t.Fatalf("lockEcho: %v", err)
	}
	locked, err := unix.IoctlGetTermios(int(tty.Fd()), ioctlReadTermios)
	if err != nil {
		t.Fatalf("read termios while locked: %v", err)
	}
	if locked.Lflag&syscall.ECHO != 0 {
		t.Error("lockEcho did not disable terminal echo in the foreground process group")
	}
	if err := unlockEcho(); err != nil {
		t.Fatalf("unlockEcho: %v", err)
	}
	close(shutdownCh)
	after, err := unix.IoctlGetTermios(int(tty.Fd()), ioctlReadTermios)
	if err != nil {
		t.Fatalf("read termios after unlock: %v", err)
	}
	if after.Lflag != before.Lflag {
		t.Errorf("unlockEcho did not restore terminal flags: got %#x, want %#x", after.Lflag, before.Lflag)
	}

	worker := exec.Command(os.Args[0], "-test.run=^TestPoolFromBackgroundProcessGroup$")
	worker.Env = pgrpTestEnv("worker")
	worker.Stdin, worker.Stdout, worker.Stderr = os.Stdin, os.Stdout, os.Stderr
	worker.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := worker.Start(); err != nil {
		t.Fatalf("start worker: %v", err)
	}

	done := make(chan error, 1)
	go func() { done <- worker.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("worker failed: %v", err)
		}
	case <-time.After(20 * time.Second):
		worker.Process.Kill()
		t.Fatal("pool start/stop hung in a background process group")
	}
}

func pgrpTestEnv(role string) []string {
	var env []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, pgrpTestRoleEnv+"=") {
			env = append(env, e)
		}
	}
	return append(env, pgrpTestRoleEnv+"="+role)
}

func openTestPTY() (master, slave *os.File, err error) {
	master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	if err = unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		master.Close()
		return nil, nil, err
	}
	n, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		master.Close()
		return nil, nil, err
	}
	slave, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		master.Close()
		return nil, nil, err
	}
	return master, slave, nil
}
