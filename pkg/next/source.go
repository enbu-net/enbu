package next

import (
	"errors"
	"io"
)

// io.ReadFull converts both a normal short tail and a broken upstream
// transfer into ErrUnexpectedEOF. Only explicit EOF ends a file here.
// Keep upstream errors even if the last read filled the buffer.
func readPart(src io.Reader, buf []byte) (int, error) {
	used, empty := 0, 0
	for used < len(buf) {
		n, err := src.Read(buf[used:])
		if n < 0 || n > len(buf)-used {
			return 0, ErrInvalid
		}
		used += n
		if errors.Is(err, io.EOF) {
			return used, nil
		}
		if err != nil {
			return 0, err
		}
		if n > 0 {
			empty = 0
			continue
		}
		empty++
		if empty >= 100 {
			return 0, io.ErrNoProgress
		}
	}
	return used, nil
}
