package github

// NextStep says what to do about an error code.
func NextStep(code string) string {
	switch code {
	case CodeAuth:
		return "run: gh auth login"
	case CodeNotFound:
		return "give the URL of an open pull request, or add -R owner/repo"
	case CodeGHMissing:
		return "install gh: https://cli.github.com"
	}
	return "read msg, correct the cause, then run the command again"
}

// Permanent reports if a retry cannot correct the error.
func (e *Error) Permanent() bool { return e.Code != CodeGHFailed }
