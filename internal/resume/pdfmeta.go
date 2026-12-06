package resume

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
)

var (
	startxrefRe = regexp.MustCompile(`startxref\s+(\d+)\s+%%EOF\s*$`)
	sizeRe      = regexp.MustCompile(`/Size\s+(\d+)`)
	rootRe      = regexp.MustCompile(`/Root\s+(\d+\s+\d+\s+R)`)
)

// SetPDFInfo sets the Title and Author of a PDF by appending an incremental
// update: a new Info dictionary, an xref section for it and a trailer that
// points back to the previous one. The original bytes stay untouched.
// Browsers set only the title, from <title>, and no author.
func SetPDFInfo(path, title, author string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	m := startxrefRe.FindSubmatch(data)
	if m == nil {
		return errors.New("pdf info: no startxref at the end of the file")
	}
	prev := string(m[1])
	i := bytes.LastIndex(data, []byte("trailer"))
	if i < 0 {
		return errors.New("pdf info: no classic trailer (xref stream PDFs are not supported)")
	}
	trailer := data[i:]
	sm, rm := sizeRe.FindSubmatch(trailer), rootRe.FindSubmatch(trailer)
	if sm == nil || rm == nil {
		return errors.New("pdf info: trailer without /Size or /Root")
	}
	size, _ := strconv.Atoi(string(sm[1]))

	var b bytes.Buffer
	b.Write(data)
	if !bytes.HasSuffix(data, []byte("\n")) {
		b.WriteByte('\n')
	}
	objAt := b.Len()
	fmt.Fprintf(&b, "%d 0 obj\n<</Title %s /Author %s /Creator (jobpilot)>>\nendobj\n", size, pdfString(title), pdfString(author))
	xrefAt := b.Len()
	fmt.Fprintf(&b, "xref\n%d 1\n%010d 00000 n \n", size, objAt)
	fmt.Fprintf(&b, "trailer\n<</Size %d /Root %s /Info %d 0 R /Prev %s>>\nstartxref\n%d\n%%%%EOF\n", size+1, rm[1], size, prev, xrefAt)
	return os.WriteFile(path, b.Bytes(), 0o600)
}

// pdfString encodes a text string: a literal for ASCII, UTF-16BE hex with a
// byte order mark otherwise.
func pdfString(s string) string {
	ascii := true
	for _, r := range s {
		if r > 126 || r < 32 {
			ascii = false
			break
		}
	}
	if ascii {
		return "(" + strings.NewReplacer(`\`, `\\`, "(", `\(`, ")", `\)`).Replace(s) + ")"
	}
	var b strings.Builder
	b.WriteString("<FEFF")
	for _, u := range utf16.Encode([]rune(s)) {
		fmt.Fprintf(&b, "%04X", u)
	}
	b.WriteString(">")
	return b.String()
}
