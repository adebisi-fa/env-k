package email

import (
	"fmt"
	"strings"
)

// VerificationEmail returns the subject and plain-text body for a sign-up or
// sign-in token mail (TS email_verifications.ts postUpdateActions, envk-branded).
func VerificationEmail(authType, email, token string, validHours int64) (string, string) {
	if validHours <= 0 {
		validHours = 24
	}
	hours := fmt.Sprintf("%d hours", validHours)
	if validHours == 1 {
		hours = "1 hour"
	}
	if authType == "sign_in" {
		return "Here's your Sign In Token for envk", fmt.Sprintf(
			"Hi %s,\n\nWelcome back to envk! Here's your single-use token for signing in:\n\n%s\n\n"+
				"It will remain valid for the next %s.\n\n"+
				"You can reply directly to this email with any questions or feedback.\n",
			email, token, hours)
	}
	return "Here's your Sign Up Token for envk", fmt.Sprintf(
		"Hi there,\n\nWelcome to envk! Here's your single-use token for signing up:\n\n%s\n\n"+
			"It will remain valid for the next %s.\n\n"+
			"You can reply directly to this email with any questions or feedback.\n",
		token, hours)
}

// RecoveryEmail returns the subject and body for the account-recovery email
// confirmation token (TS recovery_keys.ts emailAction, envk-branded).
func RecoveryEmail(firstName, orgName, token string) (string, string) {
	if firstName == "" {
		firstName = "there"
	}
	return fmt.Sprintf("%s, here's your envk Account Recovery Email Confirmation Token", firstName),
		fmt.Sprintf("Hi %s,\n\nAn attempt has been made to recover your %s envk account. "+
				"If it wasn't you, it could mean someone else has obtained your Account Recovery Key, "+
				"so you should generate a new one as soon as possible.\n\n"+
				"If it was you, here's your Email Confirmation Token:\n\n%s\n\n"+
				"Please copy it and return to the envk UI to complete the Account Recovery process.\n",
			firstName, strings.TrimSpace(orgName), token)
}
