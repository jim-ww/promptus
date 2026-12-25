// SPDX-License-Identifier: GPL-3.0-only

package tty_test

import (
	"io"
	"syscall"
	"testing"

	"github.com/jim-ww/promptus/internal/tty"
	"github.com/jim-ww/promptus/internal/tty/ttytest"
)

func open(t *testing.T) (*tty.TTY, io.ReadWriter) {
	m, s := ttytest.Open(t, 100, 30)
	tt, err := tty.New(s)
	if err != nil {
		t.Fatal(err)
	}
	return tt, m
}

func TestRawRestore(t *testing.T) {
	tt, m := open(t)
	if err := tt.Raw(); err != nil {
		t.Fatal(err)
	}
	m.Write([]byte("a"))
	if b, ok, err := tt.ReadByteTimeout(1000); b != 'a' || !ok || err != nil {
		t.Fatalf("got %q %v %v", b, ok, err)
	}
	if err := tt.Restore(); err != nil {
		t.Fatal(err)
	}
	if err := tt.Restore(); err != nil {
		t.Fatal("second restore:", err)
	}
	// canonical again: input waits for a newline
	m.Write([]byte("c"))
	if b, ok, _ := tt.ReadByteTimeout(50); ok {
		t.Errorf("read %q before a newline", b)
	}
}

func TestSizeAndErase(t *testing.T) {
	tt, _ := open(t)
	if c, r := tt.Size(); c != 100 || r != 30 {
		t.Errorf("size %dx%d", c, r)
	}
	if tt.Erase() != 0x7f {
		t.Errorf("erase %q", tt.Erase())
	}
}

func TestRead(t *testing.T) {
	tt, m := open(t)
	tt.Raw()
	defer tt.Restore()
	if _, ok, err := tt.ReadByteTimeout(0); ok || err != nil {
		t.Errorf("read with no input: %v %v", ok, err)
	}
	m.Write([]byte("xyz"))
	if b, _, _ := tt.ReadByteTimeout(1000); b != 'x' {
		t.Fatalf("got %q", b)
	}
	tt.Unread([]byte("12"))
	if got := string(tt.ReadAvailable(1000)); got != "12yz" {
		t.Errorf("got %q", got)
	}
	if got := tt.ReadAvailable(0); got != nil {
		t.Errorf("got %q", got)
	}
}

func TestWrite(t *testing.T) {
	tt, m := open(t)
	tt.Write([]byte("hi"))
	b := make([]byte, 2)
	if _, err := io.ReadFull(m, b); err != nil || string(b) != "hi" {
		t.Errorf("got %q %v", b, err)
	}
}

func TestResize(t *testing.T) {
	tt, _ := open(t)
	tt.Raw()
	defer tt.Restore()
	syscall.Kill(syscall.Getpid(), syscall.SIGWINCH)
	if _, _, err := tt.ReadByteTimeout(1000); err != tty.ErrResize {
		t.Errorf("got %v", err)
	}
	if _, ok, err := tt.ReadByteTimeout(0); ok || err != nil {
		t.Errorf("resize reported twice: %v %v", ok, err)
	}
}

func TestEOF(t *testing.T) {
	m, s := ttytest.Open(t, 80, 24)
	tt, _ := tty.New(s)
	tt.Raw()
	m.Close() // the terminal goes away
	if _, ok, err := tt.ReadByteTimeout(1000); ok || err == nil {
		t.Errorf("got %v %v", ok, err)
	}
}
