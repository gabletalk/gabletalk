package mailer

import "testing"

func TestSender(t *testing.T) {
	for _, c := range []struct{ from, name, env, hdr string }{
		{"no-reply@acme.com", "Acme Chat", "no-reply@acme.com", `"Acme Chat" <no-reply@acme.com>`},
		{"no-reply@acme.com", "", "no-reply@acme.com", "no-reply@acme.com"},
		// a name in SMTP_FROM wins over the brand's
		{"IT Desk <it@acme.com>", "Acme Chat", "it@acme.com", `"IT Desk" <it@acme.com>`},
		{"no-reply@acme.com", "团队空间", "no-reply@acme.com", "=?utf-8?q?=E5=9B=A2=E9=98=9F=E7=A9=BA=E9=97=B4?= <no-reply@acme.com>"},
		// header injection through the name is cut off
		{"no-reply@acme.com", "Acme\r\nBcc: x@evil.test", "no-reply@acme.com", `"AcmeBcc: x@evil.test" <no-reply@acme.com>`},
	} {
		env, hdr := sender(c.from, c.name)
		if env != c.env || hdr != c.hdr {
			t.Errorf("sender(%q, %q) = %q, %q; want %q, %q", c.from, c.name, env, hdr, c.env, c.hdr)
		}
	}
	if got := header("Reset your password"); got != "Reset your password" {
		t.Errorf("ASCII subject changed: %q", got)
	}
	if got := header("重置密码"); got == "重置密码" || got[:10] != "=?utf-8?q?" {
		t.Errorf("non-ASCII subject not encoded: %q", got)
	}
}
