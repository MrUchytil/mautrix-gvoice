// mautrix-gvoice - A Matrix-Google Voice puppeting bridge.
// Copyright (C) 2026 Tulir Asokan
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

package connector

import (
	"context"
	"strings"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/bridgev2/simplevent"

	"go.mau.fi/mautrix-gvoice/pkg/libgv/gvproto"
)

// Reactions sent over SMS arrive as texts quoting the message. Those are turned into real Matrix reactions
// on the message they quote.

type gvIncomingReaction struct {
	Emoji   string
	Target  string
	Removed bool
	// Media is set for reactions to a photo, video or other attachment ("Loved an image"), which carry no quote.
	Media bool
}

var gvMediaNouns = map[string]bool{
	"an image": true, "a photo": true, "a picture": true, "a video": true, "a gif": true, "a sticker": true,
	"an attachment": true, "a file": true, "an audio message": true, "a voice message": true, "a voicemail": true,
	"a contact": true, "a location": true,
}

func isGVMediaNoun(text string) bool {
	return gvMediaNouns[strings.ToLower(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(text), ".")))]
}

var gvRemovedNames = map[string]string{
	"a heart":         "❤️",
	"a like":          "👍",
	"a dislike":       "👎",
	"a laugh":         "😂",
	"an emphasis":     "‼️",
	"a question mark": "❓",
}

var gvInvisibleReplacer = strings.NewReplacer("\u200a", "", "\u200b", "", "\u2009", "", "\uFEFF", "")

func gvReactionEmojiID(emoji string) networkid.EmojiID {
	return networkid.EmojiID(strings.ReplaceAll(emoji, "️", ""))
}

func gvTidyEmoji(emoji string) string {
	if strings.ReplaceAll(emoji, "️", "") == "❤" {
		return "❤️"
	}
	return emoji
}

// unquoteGVReaction returns the text inside the quotes, or false if it isn't wrapped in quotes.
func unquoteGVReaction(text string) (string, bool) {
	text = strings.TrimSpace(text)
	for _, quotes := range gvReactionQuotePairs {
		if strings.HasPrefix(text, quotes.open) && strings.HasSuffix(text, quotes.close) &&
			len(text) >= len(quotes.open)+len(quotes.close)+1 {
			return strings.TrimSpace(text[len(quotes.open) : len(text)-len(quotes.close)]), true
		}
	}
	return "", false
}

func parseGVReaction(raw string) (*gvIncomingReaction, bool) {
	text := strings.TrimSpace(gvInvisibleReplacer.Replace(raw))
	if text == "" {
		return nil, false
	}
	if rest, ok := strings.CutPrefix(text, "Removed "); ok {
		if sep := strings.Index(rest, " from "); sep > 0 {
			target, quoted := unquoteGVReaction(rest[sep+len(" from "):])
			media := !quoted && isGVMediaNoun(rest[sep+len(" from "):])
			if !quoted && !media {
				return nil, false
			}
			name := rest[:sep]
			if emoji, ok := gvRemovedNames[name]; ok {
				return &gvIncomingReaction{Emoji: emoji, Target: target, Removed: true, Media: media}, true
			} else if isEmojiSequence(name) {
				return &gvIncomingReaction{Emoji: gvTidyEmoji(name), Target: target, Removed: true, Media: media}, true
			}
		}
		return nil, false
	}
	for _, reaction := range gvReactionEmojis {
		if rest, ok := strings.CutPrefix(text, reaction.text+" "); ok {
			if target, quoted := unquoteGVReaction(rest); quoted {
				return &gvIncomingReaction{Emoji: reaction.emoji, Target: target}, true
			} else if isGVMediaNoun(rest) {
				return &gvIncomingReaction{Emoji: reaction.emoji, Media: true}, true
			}
		}
	}
	if rest, ok := strings.CutPrefix(text, "Reacted "); ok {
		text = rest
	}
	// Google Messages and the bridge's own wording: <emoji> to “message”, or <emoji> “message”
	if sep := strings.Index(text, " "); sep > 0 {
		emoji, rest := text[:sep], strings.TrimSpace(text[sep+1:])
		if isEmojiSequence(emoji) {
			rest = strings.TrimSpace(strings.TrimPrefix(rest, "to "))
			if target, quoted := unquoteGVReaction(rest); quoted {
				return &gvIncomingReaction{Emoji: gvTidyEmoji(emoji), Target: target}, true
			}
		}
	}
	return nil, false
}

func gvMessageText(msg *gvproto.Message) string {
	if msg.GetMMS() != nil {
		return msg.GetMMS().GetText()
	}
	return msg.GetText()
}

func gvNormalizeQuote(text string) string {
	return strings.Join(strings.Fields(gvInvisibleReplacer.Replace(text)), " ")
}

// matchesGVQuote compares a quoted message with the full text, allowing the quote to be cut off with an ellipsis.
func matchesGVQuote(quote, full string) bool {
	quote, full = gvNormalizeQuote(quote), gvNormalizeQuote(full)
	if quote == "" || full == "" {
		return false
	}
	if quote == full {
		return true
	}
	for _, ellipsis := range []string{"…", "..."} {
		if prefix, ok := strings.CutSuffix(quote, ellipsis); ok && prefix != "" && strings.HasPrefix(full, strings.TrimSpace(prefix)) {
			return true
		}
	}
	return false
}

// findGVReactionTarget finds the newest earlier message that the reaction quotes.
func findGVReactionTarget(messages []*gvproto.Message, reaction *gvproto.Message, quote string) *gvproto.Message {
	for _, candidate := range messages {
		if candidate.ID == reaction.ID || candidate.Timestamp > reaction.Timestamp {
			continue
		}
		if parsed, ok := parseGVReaction(gvMessageText(candidate)); ok && parsed != nil {
			continue
		}
		if matchesGVQuote(quote, gvMessageText(candidate)) {
			return candidate
		}
	}
	return nil
}

// findGVMediaReactionTarget finds the newest earlier message with an attachment. Reactions to media name no
// text, so the latest attachment is the best guess.
func findGVMediaReactionTarget(messages []*gvproto.Message, reaction *gvproto.Message) *gvproto.Message {
	var best *gvproto.Message
	for _, candidate := range messages {
		if candidate.ID == reaction.ID || candidate.Timestamp > reaction.Timestamp || len(candidate.GetMMS().GetAttachments()) == 0 {
			continue
		}
		if best == nil || candidate.Timestamp > best.Timestamp {
			best = candidate
		}
	}
	return best
}

// queueIncomingReaction turns a reaction text into a Matrix reaction. It returns false if the message isn't one,
// or if what it reacts to isn't in the thread or isn't bridged, so that it is bridged as a text instead.
func (gc *GVClient) queueIncomingReaction(ctx context.Context, portalKey networkid.PortalKey, thread *gvproto.Thread, msg *gvproto.Message) (handled bool, err error) {
	parsed, ok := parseGVReaction(gvMessageText(msg))
	if !ok {
		return false, nil
	}
	var target *gvproto.Message
	if parsed.Media {
		target = findGVMediaReactionTarget(thread.Messages, msg)
	} else {
		target = findGVReactionTarget(thread.Messages, msg, parsed.Target)
	}
	if target == nil || !gc.isMessageBridged(ctx, target) {
		return false, nil
	}
	ts, _, sender := gc.getMessageMeta(msg)
	meta := simplevent.EventMeta{
		Type:        bridgev2.RemoteEventReaction,
		PortalKey:   portalKey,
		Sender:      sender,
		Timestamp:   ts,
		StreamOrder: msg.Timestamp,
	}
	if parsed.Removed {
		meta.Type = bridgev2.RemoteEventReactionRemove
	}
	result := gc.Main.Bridge.QueueRemoteEvent(gc.UserLogin, &simplevent.Reaction{
		EventMeta:     meta,
		TargetMessage: networkid.MessageID(target.ID),
		EmojiID:       gvReactionEmojiID(parsed.Emoji),
		Emoji:         parsed.Emoji,
	})
	if !result.Success || result.Error != nil {
		return false, result.Error
	}
	return true, nil
}
