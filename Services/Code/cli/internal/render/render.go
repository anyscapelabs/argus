package render

import (
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/formatters"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
)

func Code(code, lang string) string {
	lexer := lexers.Get(lang)
	if lexer == nil {
		lexer = lexers.Analyse(code)
	}
	if lexer == nil {
		lexer = lexers.Fallback
	}
	lexer = chroma.Coalesce(lexer)
	formatter := formatters.TTY256
	style := styles.Get("monokai")
	if style == nil {
		style = styles.Fallback
	}
	iterator, err := lexer.Tokenise(nil, code)
	if err != nil {
		return code
	}
	var b strings.Builder
	if err := formatter.Format(&b, style, iterator); err != nil {
		return code
	}
	return b.String()
}

func FormatCodeBlocks(s string) string {
	var out strings.Builder
	lines := strings.Split(s, "\n")
	inBlock := false
	var lang string
	var code strings.Builder
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			if inBlock {
				out.WriteString(Code(strings.TrimRight(code.String(), "\n"), lang))
				out.WriteString("\n")
				code.Reset()
				inBlock = false
				lang = ""
			} else {
				inBlock = true
				lang = strings.TrimSpace(strings.TrimPrefix(trimmed, "```"))
			}
			continue
		}
		if inBlock {
			code.WriteString(line + "\n")
		} else {
			out.WriteString(line + "\n")
		}
	}
	if inBlock {
		out.WriteString(Code(strings.TrimRight(code.String(), "\n"), lang))
		out.WriteString("\n")
	}
	return strings.TrimRight(out.String(), "\n")
}
