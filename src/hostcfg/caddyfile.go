package hostcfg

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
)

// Sentinel errors for host lookups.
var (
	ErrNotFound  = errors.New("no matching host block")
	ErrAmbiguous = errors.New("host block is ambiguous")
)

// File is a parsed Caddyfile. Editing methods return new file contents and
// leave the original data untouched.
type File struct {
	Data   []byte
	Blocks []Block
}

// Block is one top-level site block in a Caddyfile.
type Block struct {
	// Names are the site addresses from the block header, as written.
	Names []string
	// Start and End are byte offsets of the block in File.Data. End is
	// exclusive and includes the closing brace's line ending.
	Start, End int
	// Raw is the block exactly as written, including its trailing newline.
	Raw []byte
	// Upstream is the dial of the first reverse_proxy directive.
	Upstream string
	// ProxyStart and ProxyEnd delimit the dial token of the first
	// reverse_proxy directive in File.Data.
	ProxyStart, ProxyEnd int
	// ProxyCount is the number of reverse_proxy directives in the block.
	ProxyCount int
}

// Entry is one hostname and its upstream, as listed by Hosts.
type Entry struct {
	Hostname string
	Upstream string
}

type line struct {
	start, fullEnd int
	text           []byte
}

func splitLines(data []byte) []line {
	var lines []line
	for start := 0; start < len(data); {
		idx := bytes.IndexByte(data[start:], '\n')
		if idx < 0 {
			lines = append(lines, line{start: start, fullEnd: len(data), text: data[start:]})
			break
		}
		end := start + idx
		text := data[start:end]
		if len(text) > 0 && text[len(text)-1] == '\r' {
			text = text[:len(text)-1]
		}
		lines = append(lines, line{start: start, fullEnd: end + 1, text: text})
		start = end + 1
	}
	return lines
}

func isBlankOrComment(text []byte) bool {
	trimmed := bytes.TrimSpace(text)
	return len(trimmed) == 0 || trimmed[0] == '#'
}

// findOpenBrace returns the index of the first opening brace outside quotes
// and comments, or -1.
func findOpenBrace(text []byte) int {
	var quote byte
	for i := 0; i < len(text); i++ {
		c := text[i]
		if quote != 0 {
			if c == '\\' && quote == '"' {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'', '`':
			quote = c
		case '#':
			return -1
		case '{':
			return i
		}
	}
	return -1
}

// braceDelta counts net opening braces on a line, ignoring comments and
// quoted text.
func braceDelta(text []byte) int {
	delta := 0
	var quote byte
	for i := 0; i < len(text); i++ {
		c := text[i]
		if quote != 0 {
			if c == '\\' && quote == '"' {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'', '`':
			quote = c
		case '#':
			return delta
		case '{':
			delta++
		case '}':
			delta--
		}
	}
	return delta
}

// Parse splits a Caddyfile into top-level site blocks. Snippets, the global
// options block and other non-site blocks are skipped.
func Parse(data []byte) *File {
	f := &File{Data: data}
	lines := splitLines(data)
	for i := 0; i < len(lines); {
		ln := lines[i]
		if isBlankOrComment(ln.text) {
			i++
			continue
		}
		brace := findOpenBrace(ln.text)
		if brace < 0 {
			// The opening brace may be on the next line.
			j := i + 1
			for j < len(lines) && isBlankOrComment(lines[j].text) {
				j++
			}
			if j < len(lines) && string(bytes.TrimSpace(lines[j].text)) == "{" {
				header := string(bytes.TrimSpace(ln.text))
				depth := 1
				k := j + 1
				for k < len(lines) && depth > 0 {
					depth += braceDelta(lines[k].text)
					k++
				}
				if depth == 0 && !strings.HasPrefix(header, "(") && !strings.HasPrefix(header, "&") {
					bodyStart := lines[j].start + findOpenBrace(lines[j].text) + 1
					f.addBlock(data, ln.start, lines[k-1].fullEnd, header, bodyStart)
				}
				i = k
				continue
			}
			i++
			continue
		}
		header := strings.TrimSpace(string(ln.text[:brace]))
		if header == "" || strings.HasPrefix(header, "(") || strings.HasPrefix(header, "&") {
			// Global options, a snippet or another non-site block.
			depth := braceDelta(ln.text)
			i++
			for i < len(lines) && depth > 0 {
				depth += braceDelta(lines[i].text)
				i++
			}
			continue
		}
		depth := braceDelta(ln.text)
		bodyStart := ln.start + brace + 1
		i++
		for i < len(lines) && depth > 0 {
			depth += braceDelta(lines[i].text)
			i++
		}
		f.addBlock(data, ln.start, lines[i-1].fullEnd, header, bodyStart)
	}
	return f
}

func (f *File) addBlock(data []byte, start, end int, header string, bodyStart int) {
	b := Block{
		Names:      splitNames(header),
		Start:      start,
		End:        end,
		Raw:        data[start:end],
		ProxyStart: -1,
		ProxyEnd:   -1,
	}
	scanDirectives(data, bodyStart, end, &b)
	f.Blocks = append(f.Blocks, b)
}

func splitNames(header string) []string {
	var names []string
	for _, tok := range tokenize([]byte(header), 0) {
		for _, part := range strings.FieldsFunc(tok.value, func(r rune) bool { return r == ',' }) {
			if part != "" {
				names = append(names, part)
			}
		}
	}
	return names
}

type token struct {
	value      string
	start, end int
}

// tokenize splits one Caddyfile line into whitespace-separated tokens,
// unquoting quoted tokens and recording their offsets in the file.
func tokenize(text []byte, base int) []token {
	var toks []token
	for i := 0; i < len(text); {
		for i < len(text) && (text[i] == ' ' || text[i] == '\t' || text[i] == '\r') {
			i++
		}
		if i >= len(text) || text[i] == '#' {
			break
		}
		start := i
		var sb strings.Builder
		var quote byte
		for i < len(text) {
			c := text[i]
			if quote != 0 {
				if c == '\\' && quote == '"' && i+1 < len(text) {
					sb.WriteByte(text[i+1])
					i += 2
					continue
				}
				if c == quote {
					quote = 0
					i++
					continue
				}
				sb.WriteByte(c)
				i++
				continue
			}
			if c == ' ' || c == '\t' || c == '\r' {
				break
			}
			if c == '"' || c == '\'' || c == '`' {
				quote = c
				i++
				continue
			}
			sb.WriteByte(c)
			i++
		}
		toks = append(toks, token{value: sb.String(), start: base + start, end: base + i})
	}
	return toks
}

func scanDirectives(data []byte, bodyStart, end int, b *Block) {
	pos := bodyStart
	for pos < end {
		lineEnd := bytes.IndexByte(data[pos:end], '\n')
		var text []byte
		next := end
		if lineEnd < 0 {
			text = data[pos:end]
		} else {
			text = data[pos : pos+lineEnd]
			next = pos + lineEnd + 1
		}
		toks := tokenize(text, pos)
		for i := 0; i < len(toks); i++ {
			if toks[i].value != "reverse_proxy" {
				continue
			}
			b.ProxyCount++
			if b.ProxyCount == 1 && i+1 < len(toks) {
				b.Upstream = toks[i+1].value
				b.ProxyStart = toks[i+1].start
				b.ProxyEnd = toks[i+1].end
			}
		}
		pos = next
	}
}

// find returns every block with a site address matching host.
func (f *File) find(host string) []*Block {
	var matches []*Block
	for i := range f.Blocks {
		for _, name := range f.Blocks[i].Names {
			if CanonicalHost(name) == host {
				matches = append(matches, &f.Blocks[i])
				break
			}
		}
	}
	return matches
}

// Host returns the single block matching name. It fails when the name
// matches no block or more than one.
func (f *File) Host(name string) (*Block, error) {
	host, err := NormalizeHost(name)
	if err != nil {
		return nil, err
	}
	matches := f.find(host)
	switch len(matches) {
	case 0:
		return nil, fmt.Errorf("%w: no block matches %s", ErrNotFound, host)
	case 1:
		return matches[0], nil
	default:
		return nil, fmt.Errorf("%w: %s matches %d blocks; refusing to guess", ErrAmbiguous, host, len(matches))
	}
}

// Hosts lists every site address with its block's upstream.
func (f *File) Hosts() []Entry {
	var entries []Entry
	for i := range f.Blocks {
		b := &f.Blocks[i]
		for _, name := range b.Names {
			entries = append(entries, Entry{Hostname: CanonicalHost(name), Upstream: b.Upstream})
		}
	}
	return entries
}

// AddHost appends a new block for host with the given import snippets. It
// refuses a hostname that is already present.
func (f *File) AddHost(host, upstream string, imports []string) ([]byte, error) {
	h, err := NormalizeHost(host)
	if err != nil {
		return nil, err
	}
	dial, err := NormalizeUpstream(upstream)
	if err != nil {
		return nil, err
	}
	if matches := f.find(h); len(matches) > 0 {
		return nil, fmt.Errorf("host %s already exists", h)
	}
	return f.AppendBlock(h, dial, imports), nil
}

// UpsertHost adds host, or updates only the upstream of its existing block.
// Ambiguous duplicates are refused.
func (f *File) UpsertHost(host, upstream string, imports []string) ([]byte, error) {
	h, err := NormalizeHost(host)
	if err != nil {
		return nil, err
	}
	b, err := f.Host(h)
	switch {
	case err == nil:
		return f.ReplaceUpstream(b, upstream)
	case errors.Is(err, ErrNotFound):
		return f.AddHost(h, upstream, imports)
	default:
		return nil, err
	}
}

// AppendBlock appends a new site block with the given import snippets,
// reusing the indentation of the existing blocks.
func (f *File) AppendBlock(host, upstream string, imports []string) []byte {
	indent := f.blockIndent()
	var block strings.Builder
	block.WriteString(host)
	block.WriteString(" {\n")
	for _, imp := range imports {
		block.WriteString(indent)
		block.WriteString(imp)
		block.WriteString("\n")
	}
	block.WriteString(indent)
	block.WriteString("reverse_proxy ")
	block.WriteString(upstream)
	block.WriteString("\n}\n")

	out := append([]byte(nil), f.Data...)
	if len(out) > 0 {
		if !bytes.HasSuffix(out, []byte("\n")) {
			out = append(out, '\n')
		}
		if !bytes.HasSuffix(out, []byte("\n\n")) {
			out = append(out, '\n')
		}
	}
	return append(out, block.String()...)
}

// ExistingImports returns the import lines used by the first block that has
// any, before its reverse_proxy directive.
func (f *File) ExistingImports() []string {
	for i := range f.Blocks {
		var imports []string
		for _, rawLine := range bytes.Split(f.Blocks[i].Raw, []byte("\n")) {
			trimmed := strings.TrimSpace(string(rawLine))
			if strings.HasPrefix(trimmed, "reverse_proxy") {
				break
			}
			if strings.HasPrefix(trimmed, "import ") {
				imports = append(imports, trimmed)
			}
		}
		if len(imports) > 0 {
			return imports
		}
	}
	return nil
}

// blockIndent detects the indentation used inside existing site blocks.
func (f *File) blockIndent() string {
	for i := range f.Blocks {
		for _, rawLine := range bytes.Split(f.Blocks[i].Raw, []byte("\n")) {
			s := string(rawLine)
			trimmed := strings.TrimSpace(s)
			if trimmed == "" || strings.HasPrefix(trimmed, "reverse_proxy") {
				continue
			}
			if len(s) > 0 && (s[0] == ' ' || s[0] == '\t') {
				return s[:len(s)-len(strings.TrimLeft(s, " \t"))]
			}
		}
	}
	return "\t"
}

// EditHost replaces only the reverse_proxy dial of the block matching
// name. Every other byte of the file is preserved.
func (f *File) EditHost(name, upstream string) ([]byte, error) {
	b, err := f.Host(name)
	if err != nil {
		return nil, err
	}
	return f.ReplaceUpstream(b, upstream)
}

// ReplaceUpstream replaces the dial of a block's single reverse_proxy
// directive.
func (f *File) ReplaceUpstream(b *Block, upstream string) ([]byte, error) {
	dial, err := NormalizeUpstream(upstream)
	if err != nil {
		return nil, err
	}
	if b.ProxyCount == 0 {
		return nil, fmt.Errorf("block has no reverse_proxy directive")
	}
	if b.ProxyCount > 1 {
		return nil, fmt.Errorf("block has %d reverse_proxy directives; refusing to guess", b.ProxyCount)
	}
	if b.ProxyStart < 0 || b.ProxyEnd <= b.ProxyStart {
		return nil, fmt.Errorf("reverse_proxy has no upstream")
	}
	out := make([]byte, 0, len(f.Data)-(b.ProxyEnd-b.ProxyStart)+len(dial))
	out = append(out, f.Data[:b.ProxyStart]...)
	out = append(out, dial...)
	out = append(out, f.Data[b.ProxyEnd:]...)
	return out, nil
}

// RemoveHost deletes the block matching name and nothing else.
func (f *File) RemoveHost(name string) ([]byte, error) {
	b, err := f.Host(name)
	if err != nil {
		return nil, err
	}
	return f.RemoveBlock(b), nil
}

// RemoveBlock deletes exactly the bytes of one block.
func (f *File) RemoveBlock(b *Block) []byte {
	out := make([]byte, 0, len(f.Data)-(b.End-b.Start))
	out = append(out, f.Data[:b.Start]...)
	out = append(out, f.Data[b.End:]...)
	return out
}

// ShowHost returns the raw block matching name.
func (f *File) ShowHost(name string) ([]byte, error) {
	b, err := f.Host(name)
	if err != nil {
		return nil, err
	}
	return b.Raw, nil
}
