package provider

import (
	"bufio"
	"io"
	"strings"
)

func streamSSE(r io.Reader, handle func(event, data string)) error {
	br := bufio.NewReader(r)
	var event string
	var data strings.Builder
	flush := func() {
		if data.Len() == 0 && event == "" {
			return
		}
		handle(event, strings.TrimRight(data.String(), "\n"))
		event = ""
		data.Reset()
	}
	for {
		line, err := br.ReadString('\n')
		if len(line) > 0 {
			trimmed := strings.TrimRight(line, "\r\n")
			if trimmed == "" {
				flush()
			} else if strings.HasPrefix(trimmed, ":") {
			} else if strings.HasPrefix(trimmed, "event:") {
				event = strings.TrimSpace(strings.TrimPrefix(trimmed, "event:"))
			} else if strings.HasPrefix(trimmed, "data:") {
				data.WriteString(strings.TrimPrefix(trimmed, "data:"))
				data.WriteString("\n")
			}
		}
		if err != nil {
			if err == io.EOF {
				flush()
				return nil
			}
			return err
		}
	}
}
