package dotenv

import "fmt"

func tooManyEntriesError() error { return fmt.Errorf("%w: too many entries", ErrInvalid) }

// validateFormat checks the same canonical output constraints as Format
// without sorting or allocating its discarded representation.
func validateFormat(secrets map[string]string) error {
	if len(secrets) > MaxEntries {
		return tooManyEntriesError()
	}
	for key, value := range secrets {
		if err := validateAssignment(key, value); err != nil {
			return err
		}
	}
	var size formatSize
	for key, value := range secrets {
		if err := size.add(len(key) + len("=\"\"\n")); err != nil {
			return err
		}
		if _, err := escaper.WriteString(&size, value); err != nil {
			return err
		}
	}
	return nil
}

// formatSize counts the actual escaper output, including expanded characters,
// and refuses the same size limit as Format before accumulating more bytes.
type formatSize struct{ bytes int }

func (s *formatSize) add(n int) error {
	if n > MaxBytes-s.bytes {
		return fmt.Errorf("%w: output too large", ErrInvalid)
	}
	s.bytes += n
	return nil
}

func (s *formatSize) Write(p []byte) (int, error) {
	if err := s.add(len(p)); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (s *formatSize) WriteString(p string) (int, error) {
	if err := s.add(len(p)); err != nil {
		return 0, err
	}
	return len(p), nil
}
