// Package auth provides user authentication and authorization.
// email_payload.go defines the event payload for async email delivery.
package auth

// EmailPayload is the event data for an email.send.requested event.
// It carries everything needed to send an email without coupling the
// consumer to any specific email template or auth flow.
type EmailPayload struct {
	To      string `json:"to"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
}
