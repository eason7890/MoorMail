package mail

import (
	"fmt"
	"strings"
	"time"
)

// CalendarEvent 表示解析出的会议邀请（iTIP/iCalendar）。
type CalendarEvent struct {
	Summary   string   `json:"summary"`
	Start     string   `json:"start"`
	End       string   `json:"end"`
	Location  string   `json:"location"`
	Organizer string   `json:"organizer"`
	Attendees []string `json:"attendees"`
	UID       string   `json:"uid"`
	Method    string   `json:"method"`
}

func unfoldICS(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var lines []string
	var cur string
	for _, ln := range strings.Split(s, "\n") {
		if (strings.HasPrefix(ln, " ") || strings.HasPrefix(ln, "\t")) && cur != "" {
			cur += ln[1:]
			continue
		}
		if cur != "" {
			lines = append(lines, cur)
		}
		cur = ln
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

func icsUnescape(v string) string {
	v = strings.ReplaceAll(v, "\\n", "\n")
	v = strings.ReplaceAll(v, "\\N", "\n")
	v = strings.ReplaceAll(v, "\\,", ",")
	v = strings.ReplaceAll(v, "\\;", ";")
	v = strings.ReplaceAll(v, "\\\\", "\\")
	return v
}

// ParseICS 解析 iCalendar 文本，返回首个 VEVENT 的关键字段。
func ParseICS(data []byte) *CalendarEvent {
	txt := string(data)
	lines := unfoldICS(txt)
	ev := &CalendarEvent{}
	inEvent := false
	for _, ln := range lines {
		up := strings.ToUpper(strings.TrimSpace(ln))
		switch {
		case up == "BEGIN:VEVENT":
			inEvent = true
			continue
		case up == "END:VEVENT":
			if ev.Summary != "" || ev.UID != "" || ev.Start != "" {
				goto done
			}
			inEvent = false
		}
		if !inEvent {
			if strings.HasPrefix(up, "METHOD:") && ev.Method == "" {
				ev.Method = strings.TrimSpace(ln[len("METHOD:"):])
			}
			continue
		}
		// 处理带参数键，如 DTSTART;TZID=...:value
		key := ln
		val := ""
		if i := strings.Index(ln, ":"); i >= 0 {
			key, val = ln[:i], ln[i+1:]
		}
		baseKey := key
		if j := strings.Index(baseKey, ";"); j >= 0 {
			baseKey = baseKey[:j]
		}
		switch strings.ToUpper(strings.TrimSpace(baseKey)) {
		case "SUMMARY":
			ev.Summary = icsUnescape(val)
		case "DTSTART":
			ev.Start = normalizeICSDate(val)
		case "DTEND":
			ev.End = normalizeICSDate(val)
		case "LOCATION":
			ev.Location = icsUnescape(val)
		case "ORGANIZER":
			ev.Organizer = extractICSMail(val)
		case "ATTENDEE":
			if m := extractICSMail(val); m != "" {
				ev.Attendees = append(ev.Attendees, m)
			}
		case "UID":
			ev.UID = strings.TrimSpace(val)
		}
	}
done:
	if ev.Summary == "" && ev.UID == "" && ev.Start == "" {
		return nil
	}
	return ev
}

func extractICSMail(v string) string {
	v = strings.TrimSpace(v)
	if i := strings.Index(strings.ToLower(v), "mailto:"); i >= 0 {
		return strings.TrimSpace(v[i+len("mailto:"):])
	}
	return v
}

func normalizeICSDate(v string) string {
	v = strings.TrimSpace(v)
	layouts := []string{"20060102T150405Z", "20060102T150405", "20060102T1504", "20060102", "2006-01-02T15:04:05Z07:00"}
	for _, l := range layouts {
		if t, err := time.Parse(l, v); err == nil {
			return t.Format("2006-01-02 15:04")
		}
	}
	return v
}

// BuildICSReply 生成标准 iTIP METHOD:REPLY 的 .ics 文本。
func BuildICSReply(ev *CalendarEvent, attendee, partstat string) string {
	if ev == nil {
		return ""
	}
	if partstat == "" {
		partstat = "ACCEPTED"
	}
	uid := ev.UID
	if uid == "" {
		uid = fmt.Sprintf("moormail-%d", time.Now().UnixNano())
	}
	now := time.Now().UTC().Format("20060102T150405Z")
	var b strings.Builder
	b.WriteString("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//moormail//EN\r\nMETHOD:REPLY\r\nBEGIN:VEVENT\r\n")
	b.WriteString("UID:" + uid + "\r\n")
	if ev.Summary != "" {
		b.WriteString("SUMMARY:" + strings.ReplaceAll(ev.Summary, "\n", "\\n") + "\r\n")
	}
	b.WriteString("DTSTAMP:" + now + "\r\n")
	if ev.Organizer != "" {
		b.WriteString("ORGANIZER:mailto:" + ev.Organizer + "\r\n")
	}
	if attendee != "" {
		b.WriteString("ATTENDEE;PARTSTAT=" + partstat + ";ROLE=REQ-PARTICIPANT:mailto:" + attendee + "\r\n")
	}
	b.WriteString("END:VEVENT\r\nEND:VCALENDAR\r\n")
	return b.String()
}
