// Package tty provides raw terminal access through /dev/tty.
//
// Input is read only while a line is being edited, never in the background:
// outside of editing, the bytes belong to readline and to running commands.
package tty

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

type TTY struct {
	f       *os.File
	fd      int
	saved   *unix.Termios
	pending []byte
}

func Open() (*TTY, error) {
	f, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	return &TTY{f: f, fd: int(f.Fd())}, nil
}

// Raw switches to raw mode, remembering the current mode (readline's) for Restore.
func (t *TTY) Raw() error {
	cur, err := unix.IoctlGetTermios(t.fd, unix.TCGETS)
	if err != nil {
		return err
	}
	saved := *cur
	t.saved = &saved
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

// ReadByte returns the next input byte, waiting at most timeoutMs
// (negative: forever). ok is false on timeout.
func (t *TTY) ReadByteTimeout(timeoutMs int) (b byte, ok bool, err error) {
	if len(t.pending) > 0 {
		b = t.pending[0]
		t.pending = t.pending[1:]
		return b, true, nil
	}
	if timeoutMs >= 0 {
		ready, err := t.poll(timeoutMs)
		if err != nil || !ready {
			return 0, false, err
		}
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

func (t *TTY) poll(timeoutMs int) (bool, error) {
	fds := []unix.PollFd{{Fd: int32(t.fd), Events: unix.POLLIN}}
	for {
		n, err := unix.Poll(fds, timeoutMs)
		if err == unix.EINTR {
			continue
		}
		return n > 0, err
	}
}
