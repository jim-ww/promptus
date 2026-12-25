// SPDX-License-Identifier: GPL-3.0-only

// Package tty provides raw terminal access through /dev/tty.
//
// Input is read only while a line is being edited, never in the background:
// outside of editing, the bytes belong to readline and to running commands.
package tty

import (
	"errors"
	"os"
	"os/signal"

	"golang.org/x/sys/unix"
)

// ErrResize is returned by ReadByteTimeout when the terminal was resized.
var ErrResize = errors.New("tty: resized")

type TTY struct {
	f       *os.File
	fd      int
	saved   *unix.Termios
	pending []byte
	wake    [2]int // self-pipe written on SIGWINCH
	erase   byte   // the tty's erase character: what Backspace sends
}

// Open opens the controlling terminal.
func Open() (*TTY, error) {
	f, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	return New(f)
}

// New uses f, a terminal opened for reading and writing.
func New(f *os.File) (*TTY, error) {
	t := &TTY{f: f, fd: int(f.Fd())}
	if cur, err := unix.IoctlGetTermios(t.fd, unix.TCGETS); err == nil {
		t.erase = cur.Cc[unix.VERASE]
	}
	if err := unix.Pipe2(t.wake[:], unix.O_NONBLOCK|unix.O_CLOEXEC); err != nil {
		return nil, err
	}
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, unix.SIGWINCH)
	go func() {
		for range ch {
			unix.Write(t.wake[1], []byte{0})
		}
	}()
	return t, nil
}

// Raw switches to raw mode, remembering the current mode (readline's) for Restore.
func (t *TTY) Raw() error {
	cur, err := unix.IoctlGetTermios(t.fd, unix.TCGETS)
	if err != nil {
		return err
	}
	saved := *cur
	t.saved = &saved
	t.erase = cur.Cc[unix.VERASE]
	t.drainWake() // resizes while not editing do not matter
	raw := *cur
	raw.Iflag &^= unix.ICRNL | unix.INLCR | unix.IGNCR | unix.IXON
	raw.Lflag &^= unix.ICANON | unix.ECHO | unix.ISIG | unix.IEXTEN
	raw.Cc[unix.VMIN] = 1
	raw.Cc[unix.VTIME] = 0
	return unix.IoctlSetTermios(t.fd, unix.TCSETS, &raw)
}

func (t *TTY) Restore() error {
	if t.saved == nil {
		return nil
	}
	err := unix.IoctlSetTermios(t.fd, unix.TCSETS, t.saved)
	t.saved = nil
	return err
}

func (t *TTY) Size() (cols, rows int) {
	ws, err := unix.IoctlGetWinsize(t.fd, unix.TIOCGWINSZ)
	if err != nil || ws.Col == 0 {
		return 80, 24
	}
	return int(ws.Col), int(ws.Row)
}

func (t *TTY) Write(b []byte) (int, error) { return t.f.Write(b) }

// Erase is the byte the Backspace key sends (the tty's VERASE).
func (t *TTY) Erase() byte { return t.erase }

// ReadAvailable returns the bytes that arrive within timeoutMs, without
// waiting longer once input stops.
func (t *TTY) ReadAvailable(timeoutMs int) []byte {
	var out []byte
	for {
		b, ok, err := t.ReadByteTimeout(timeoutMs)
		if err != nil || !ok {
			return out
		}
		out = append(out, b)
		timeoutMs = 0
	}
}

// Unread puts bytes back in front of the input.
func (t *TTY) Unread(b []byte) {
	t.pending = append(append([]byte{}, b...), t.pending...)
}

// ReadByteTimeout returns the next input byte, waiting at most timeoutMs
// (negative: forever). ok is false on timeout; err is ErrResize when the
// terminal was resized meanwhile.
func (t *TTY) ReadByteTimeout(timeoutMs int) (b byte, ok bool, err error) {
	if len(t.pending) > 0 {
		b = t.pending[0]
		t.pending = t.pending[1:]
		return b, true, nil
	}
	ready, resized, err := t.poll(timeoutMs)
	if err != nil {
		return 0, false, err
	}
	if resized {
		t.drainWake()
		return 0, false, ErrResize
	}
	if !ready {
		return 0, false, nil
	}
	var buf [1]byte
	for {
		n, err := unix.Read(t.fd, buf[:])
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return 0, false, err
		}
		if n == 0 {
			return 0, false, errors.New("tty: EOF")
		}
		return buf[0], true, nil
	}
}

func (t *TTY) poll(timeoutMs int) (ready, resized bool, err error) {
	fds := []unix.PollFd{
		{Fd: int32(t.fd), Events: unix.POLLIN},
		{Fd: int32(t.wake[0]), Events: unix.POLLIN},
	}
	for {
		n, err := unix.Poll(fds, timeoutMs)
		if err == unix.EINTR {
			continue
		}
		if err != nil || n == 0 {
			return false, false, err
		}
		return fds[0].Revents != 0, fds[1].Revents&unix.POLLIN != 0, nil
	}
}

func (t *TTY) drainWake() {
	var buf [64]byte
	for {
		if n, _ := unix.Read(t.wake[0], buf[:]); n <= 0 {
			return
		}
	}
}
