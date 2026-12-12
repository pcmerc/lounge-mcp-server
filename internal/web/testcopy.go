package web

import "errors"

// A test copy (-test-copy) is a second Lounge started on a copy of the real
// data, typically a restored backup, to look around. Its data holds real
// people's email addresses and phones' push subscriptions, and with the
// real secret key it could reach them, so it never sends either: every
// email goes through sendMail or adminTestMail, and every push through
// pushTo, which all stop here. (Scheduled posts and automatic backups are
// off too; see cmd/mcp-server.)
var errTestCopy = errors.New("this is a test copy of the Lounge (-test-copy): it doesn't send emails or push notifications")
