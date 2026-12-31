package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
)

type inputLine struct {
	data []byte
	err  error
}

// lines serves one request per line. A blocked read of standard input cannot
// be cancelled, so it runs apart and is abandoned when the session stops.
func (s *session) lines(in io.Reader, out io.Writer) error {
	input := make(chan inputLine)
	go readLines(s.ctx, in, input)
	enc := json.NewEncoder(out)
	for {
		var line inputLine
		var open bool
		select {
		case <-s.ctx.Done():
			return errCancel
		case line, open = <-input:
		}
		if !open || line.err != nil {
			return line.err
		}
		o, err := parseOperation(line.data)
		r := failure(err)
		if err == nil {
			r = s.call(o)
		}
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
}

func readLines(ctx context.Context, in io.Reader, lines chan<- inputLine) {
	defer close(lines)
	send := func(line inputLine) bool {
		select {
		case lines <- line:
			return true
		case <-ctx.Done():
			return false
		}
	}
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 4096), requestLimit)
	for scanner.Scan() {
		if !send(inputLine{data: bytes.Clone(scanner.Bytes())}) {
			return
		}
	}
	if err := scanner.Err(); err != nil {
		send(inputLine{err: err})
	}
}
