package mail

import "strings"

// Classify maps an inbound message to bounce, opt-out or reply, plus an intent
// label the inbox renders.
func Classify(from, subject, body string) (kind, intent string) {
	f := strings.ToLower(from)
	s := strings.ToLower(subject)
	b := strings.ToLower(body)
	all := s + "\n" + b
	if strings.Contains(f, "mailer-daemon") || strings.Contains(f, "postmaster") ||
		strings.Contains(s, "undeliverable") || strings.Contains(s, "delivery status notification") ||
		strings.Contains(s, "mail delivery failed") || strings.Contains(s, "failure notice") {
		return "bounce", "bounce"
	}
	for _, phrase := range []string{"unsubscribe", "remove me", "no thanks", "no thank you", "stop emailing", "opt out", "opt-out", "do not email", "don't email", "leave me alone"} {
		if strings.Contains(all, phrase) {
			return "optout", "opt-out"
		}
	}
	switch {
	case containsAny(all, "interested", "tell me more", "send me", "book a call", "let's talk", "sounds good", "yes please", "worth a look", "walk me through"):
		return "reply", "interested"
	case containsAny(all, "next quarter", "q1", "q2", "q3", "q4", "not now", "circle back", "later this year", "ping me in", "bad timing"):
		return "reply", "defer"
	case containsAny(all, "not my call", "speak to", "reach out to", "copy ", "cc ", "the right person", "forwarding"):
		return "reply", "referral"
	case containsAny(all, "already have", "no budget", "not a fit", "we're good", "we are good", "no need"):
		return "reply", "not_now"
	default:
		return "reply", "reply"
	}
}

func containsAny(s string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}
