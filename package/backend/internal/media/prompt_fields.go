package media

import (
	"bytes"
	"encoding/json/jsontext"
	"iter"
)

// promptMembers reads one level of a ComfyUI object. Plugins can write values
// such as [NaN] anywhere in a node. Only the boundaries of a member's value
// matter here; callers interpret the fields they use.
func promptMembers(data []byte) iter.Seq2[string, jsontext.Value] {
	return func(yield func(string, jsontext.Value) bool) {
		const space = " \t\r\n"
		data, ok := bytes.CutPrefix(bytes.TrimLeft(data, space), []byte("{"))
		if !ok {
			return
		}
		for {
			data = bytes.TrimLeft(data, space+",")
			if len(data) == 0 || data[0] == '}' {
				return
			}
			n := promptValueLen(data)
			if n == 0 {
				data = data[1:]
				continue
			}
			key := data[:n]
			data = bytes.TrimLeft(data[n:], space)
			if key[0] != '"' || len(data) == 0 || data[0] != ':' {
				continue
			}
			data = bytes.TrimLeft(data[1:], space)
			n = promptValueLen(data)
			if n > 0 && !yield(literal(key), data[:n]) {
				return
			}
			data = data[n:]
		}
	}
}

// Bound strings and nested containers without interpreting their contents.
// An unfinished container still exposes its complete leading members.
func promptValueLen(data []byte) int {
	if len(data) == 0 {
		return 0
	}
	switch data[0] {
	case '"', '{', '[':
		depth := 0
		for i := 0; i < len(data); i++ {
			switch data[i] {
			case '"':
				for i++; i < len(data); i++ {
					if data[i] == '"' {
						break
					}
					if data[i] == '\\' {
						i++
					}
				}
				if depth == 0 {
					return min(i+1, len(data))
				}
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return i + 1
				}
			}
		}
	default:
		if n := bytes.IndexAny(data, " \t\r\n,:\"{}[]"); n >= 0 {
			return n
		}
	}
	return len(data)
}
