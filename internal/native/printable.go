package native

import "io"

// PrintableWriter replaces the control characters of site data (escape sequences in a log line)
// with '?', and keeps new lines and tabs.
func PrintableWriter(w io.Writer) io.Writer { return printable{w} }

type printable struct{ w io.Writer }

func (p printable) Write(b []byte) (int, error) {
	out := make([]byte, len(b))
	for i, c := range b {
		if (c < 0x20 && c != '\n' && c != '\t') || c == 0x7f {
			c = '?'
		}
		out[i] = c
	}
	if _, err := p.w.Write(out); err != nil {
		return 0, err
	}
	return len(b), nil
}
