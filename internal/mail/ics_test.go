package mail

import (
	"strings"
	"testing"
)

const sampleICS = `BEGIN:VCALENDAR
VERSION:2.0
METHOD:REQUEST
BEGIN:VEVENT
UID:abc-123@example.com
SUMMARY:产品评审会
DTSTART:20260101T100000Z
DTEND:20260101T110000Z
LOCATION:会议室 A
ORGANIZER;CN=Boss:mailto:boss@example.com
ATTENDEE;CN=Alice:mailto:alice@example.com
ATTENDEE:mailto:bob@example.com
END:VEVENT
END:VCALENDAR
`

func TestParseICS(t *testing.T) {
	ev := ParseICS([]byte(sampleICS))
	if ev == nil {
		t.Fatal("nil event")
	}
	if ev.Summary != "产品评审会" || ev.UID != "abc-123@example.com" {
		t.Fatalf("bad parse: %+v", ev)
	}
	if ev.Organizer != "boss@example.com" || len(ev.Attendees) != 2 {
		t.Fatalf("organizer/attendees: %+v", ev)
	}
	if ev.Start == "" || ev.Method != "REQUEST" {
		t.Fatalf("start/method: %+v", ev)
	}
	reply := BuildICSReply(ev, "me@x.com", "ACCEPTED")
	if !strings.Contains(reply, "METHOD:REPLY") || !strings.Contains(reply, "PARTSTAT=ACCEPTED") || !strings.Contains(reply, "UID:abc-123@example.com") {
		t.Fatalf("bad reply ICS: %s", reply)
	}
}
