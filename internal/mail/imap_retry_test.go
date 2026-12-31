package mail

import (
	"errors"
	"testing"
)

func TestIsTransientOutlookIMAPAuthErr(t *testing.T) {
	cases := []struct {
		err  error
		want bool
	}{
		{nil, false},
		{errors.New("IMAP XOAUTH2 认证失败: imap: NO User is authenticated but not connected."), true},
		{errors.New("imap: BAD User is authenticated but not connected"), true},
		{errors.New("imap: NO BACKENDAUTHENTICATE failed"), true},
		{errors.New("imap: NO Server Unavailable. 15"), true},
		{errors.New("IMAP XOAUTH2 认证失败: imap: NO AUTHENTICATE failed."), false},
		{errors.New("IMAP 登录失败: invalid credentials"), false},
	}
	for _, tc := range cases {
		if got := isTransientOutlookIMAPAuthErr(tc.err); got != tc.want {
			t.Errorf("isTransientOutlookIMAPAuthErr(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}
