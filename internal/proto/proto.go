// SPDX-License-Identifier: GPL-3.0-only

// Package proto implements the message framing between the bash glue and the editor.
//
// A message is a header line "<kind> <len> [args...]\n" followed by exactly
// <len> bytes of body. The glue reads the body with `read -N`, which reads in
// blocks; plain `read` on a pipe costs one syscall per byte.
package proto

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"
)

type Msg struct {
	Kind string
	Args []string
	Body string
}

type Conn struct {
	r   *bufio.Reader
	w   io.Writer
	out strings.Builder
}

func New(r io.Reader, w io.Writer) *Conn {
	return &Conn{r: bufio.NewReader(r), w: w}
}

func (c *Conn) Read() (Msg, error) {
	line, err := c.r.ReadString('\n')
	if err != nil {
		return Msg{}, err
	}
	f := strings.Fields(line)
	if len(f) < 2 {
		return Msg{}, fmt.Errorf("proto: bad header %q", line)
	}
	n, err := strconv.Atoi(f[1])
	if err != nil || n < 0 {
		return Msg{}, fmt.Errorf("proto: bad length in %q", line)
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(c.r, body); err != nil {
		return Msg{}, err
	}
	return Msg{Kind: f[0], Args: f[2:], Body: string(body)}, nil
}

// Send queues a message; Flush writes all queued messages at once.
func (c *Conn) Send(kind, body string, args ...string) {
	b := &c.out
	b.WriteString(kind)
	b.WriteByte(' ')
	b.WriteString(strconv.Itoa(len(body)))
	for _, a := range args {
		b.WriteByte(' ')
		b.WriteString(a)
	}
	b.WriteByte('\n')
	b.WriteString(body)
}

func (c *Conn) Flush() error {
	_, err := io.WriteString(c.w, c.out.String())
	c.out.Reset()
	return err
}
