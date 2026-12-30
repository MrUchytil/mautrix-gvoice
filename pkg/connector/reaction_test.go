package connector

import (
	"testing"

	"go.mau.fi/mautrix-gvoice/pkg/libgv/gvproto"
)

func TestNormalizeGVReactionText(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"loved curly quote", "Loved “Bernadette is 20 weeks old today!”", "❤️ “Bernadette is 20 weeks old today!”"},
		{"liked straight quote", `Liked "See you soon"`, `👍 "See you soon"`},
		{"laughed at", `Laughed at 'That was funny'`, `😂 'That was funny'`},
		{"disliked", `Disliked “No thanks”`, `👎 “No thanks”`},
		{"emphasized", `Emphasized “We made it!”`, `‼️ “We made it!”`},
		{"questioned", `Questioned “Are we there yet?”`, `❓ “Are we there yet?”`},
		{"ordinary text", "Loved this update!", "Loved this update!"},
		{"unquoted text", "Loved Bernadette is 20 weeks old", "Loved Bernadette is 20 weeks old"},
		{"incomplete quote", `Loved "unfinished`, `Loved "unfinished`},
		{"custom emoji", `Reacted 🥳 to “We did it!”`, `🥳 “We did it!”`},
		{"emoji with modifier", `Reacted 👏🏽 to great news`, `👏🏽 great news`},
		{"joined emoji", `Reacted 👨‍👩‍👧‍👦 to “Family time”`, `👨‍👩‍👧‍👦 “Family time”`},
		{"not an emoji reaction", `Reacted warmly to “Good news”`, `Reacted warmly to “Good news”`},
		{"missing target", `Reacted 🥳 to `, `Reacted 🥳 to `},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := normalizeGVReactionText(tt.in); got != tt.want {
				t.Errorf("normalizeGVReactionText(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestParseGVReaction(t *testing.T) {
	tests := []struct {
		in      string
		emoji   string
		target  string
		removed bool
		ok      bool
	}{
		{" ​❤​ to “ Hello there ” ", "❤️", "Hello there", false, true},
		{"Removed ❤ from “Hello there”", "❤️", "Hello there", true, true},
		{"Removed a heart from “Hello there”", "❤️", "Hello there", true, true},
		{"🙏 “Hello there”", "🙏", "Hello there", false, true},
		{"Loved “Hello there”", "❤️", "Hello there", false, true},
		{"Reacted 🥳 to “Hello there”", "🥳", "Hello there", false, true},
		{"Loved this update!", "", "", false, false},
		{"❤ to you", "", "", false, false},
		{"Loved an image", "❤️", "", false, true},
		{"Liked a video", "👍", "", false, true},
		{"Removed a like from an image", "👍", "", true, true},
		{"Loved an apple", "", "", false, false},
	}
	for _, tt := range tests {
		got, ok := parseGVReaction(tt.in)
		if ok != tt.ok || (ok && (got.Emoji != tt.emoji || got.Target != tt.target || got.Removed != tt.removed)) {
			t.Errorf("parseGVReaction(%q) = %+v, %v", tt.in, got, ok)
		}
	}
	if got, _ := parseGVReaction("Loved an image"); got == nil || !got.Media {
		t.Error("media reaction not flagged")
	}
	if !matchesGVQuote("Hello th…", "Hello there, friend") || matchesGVQuote("Bye", "Hello") {
		t.Error("matchesGVQuote wrong")
	}
}

func TestFindGVMediaReactionTarget(t *testing.T) {
	photo := func(id string, ts int64) *gvproto.Message {
		return &gvproto.Message{ID: id, Timestamp: ts, MMS: &gvproto.MMSMessage{Attachments: []*gvproto.Attachment{{MediaType: gvproto.Attachment_PHOTO, MimeType: "image/jpeg"}}}}
	}
	video := func(id string, ts int64) *gvproto.Message {
		return &gvproto.Message{ID: id, Timestamp: ts, MMS: &gvproto.MMSMessage{Attachments: []*gvproto.Attachment{{MediaType: gvproto.Attachment_VIDEO, MimeType: "video/mp4"}}}}
	}
	text := &gvproto.Message{ID: "t", Timestamp: 40, Text: "hi"}
	react := &gvproto.Message{ID: "r", Timestamp: 50, Text: "Loved an image"}
	later := photo("later", 60)
	msgs := []*gvproto.Message{photo("p1", 10), photo("p2", 30), video("v1", 35), text, later, react}
	if got := findGVMediaReactionTarget(msgs, react, "image"); got == nil || got.ID != "p2" {
		t.Errorf("image reaction should hit the nearest earlier photo p2, got %v", got.GetID())
	}
	if got := findGVMediaReactionTarget(msgs, react, "video"); got == nil || got.ID != "v1" {
		t.Errorf("video reaction should hit v1, got %v", got.GetID())
	}
	if got := findGVMediaReactionTarget(msgs, react, ""); got == nil || got.ID != "v1" {
		t.Errorf("unspecified media should hit the nearest attachment v1, got %v", got.GetID())
	}
	if got := findGVMediaReactionTarget(msgs, react, "audio"); got == nil || got.ID != "v1" {
		t.Errorf("no audio: fall back to nearest attachment v1, got %v", got.GetID())
	}
	if got := findGVMediaReactionTarget([]*gvproto.Message{text, react}, react, "image"); got != nil {
		t.Error("no attachment should give no target")
	}
	for in, kind := range map[string]string{"Loved an image": "image", "Liked a video": "video", "Loved a file": "", "Removed a like from a photo": "image"} {
		got, ok := parseGVReaction(in)
		if !ok || got.MediaKind != kind {
			t.Errorf("%q kind = %+v, want %q", in, got, kind)
		}
	}
}
