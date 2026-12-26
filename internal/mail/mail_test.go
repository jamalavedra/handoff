package mail

import (
	"bufio"
	"net"
	"strings"
	"testing"
)

func TestSendHeaders(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	got := make(chan string, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		say := func(s string) { _, _ = c.Write([]byte(s + "\r\n")) }
		say("220 test")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			switch {
			case strings.HasPrefix(line, "DATA"):
				say("354 go")
				var b strings.Builder
				for {
					line, err := r.ReadString('\n')
					if err != nil || line == ".\r\n" {
						break
					}
					b.WriteString(line)
				}
				got <- b.String()
				say("250 ok")
			case strings.HasPrefix(line, "QUIT"):
				say("221 bye")
				return
			default:
				say("250 ok")
			}
		}
	}()
	m := &Mailer{URL: "smtp://" + l.Addr().String(), From: "Handoff <no-reply@x.test>"}
	if err := m.Send("ana@x.test", "Año\r\nBcc: evil@x.test", "Hello", "List-Unsubscribe: <https://x.test/u>"); err != nil {
		t.Fatal(err)
	}
	head, body, _ := strings.Cut(<-got, "\r\n\r\n")
	if !strings.Contains(head, "\r\nList-Unsubscribe: <https://x.test/u>") || strings.Contains(head, "\r\nBcc:") || strings.TrimSpace(body) != "Hello" {
		t.Errorf("%s\n--\n%s", head, body)
	}
}
