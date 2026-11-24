package oauth

import "testing"

// email_verified 是三态信号：缺省表示来源没给断言，只有 IdP 明确发布的
// true/false 才算数。自动合并账户必须能区分「未验证」和「没提」。
func TestParseEmailVerifiedClaim(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		want    *bool
		wantSet bool
	}{
		{name: "boolean true", raw: `{"email":"a@b.c","email_verified":true}`, wantSet: true},
		{name: "boolean false", raw: `{"email":"a@b.c","email_verified":false}`, wantSet: true},
		{name: "string true", raw: `{"email_verified":"true"}`, wantSet: true},
		{name: "string false", raw: `{"email_verified":"FALSE"}`, wantSet: true},
		{name: "absent stays unknown", raw: `{"email":"a@b.c"}`},
		{name: "number stays unknown", raw: `{"email_verified":1}`},
		{name: "unexpected string stays unknown", raw: `{"email_verified":"yes"}`},
		{name: "empty raw", raw: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseEmailVerifiedClaim(tc.raw)
			if !tc.wantSet {
				if got != nil {
					t.Fatalf("expected unknown (nil), got %v", *got)
				}
				return
			}
			if got == nil {
				t.Fatal("expected an explicit verification flag, got nil")
			}
			expected := tc.name == "boolean true" || tc.name == "string true"
			if *got != expected {
				t.Fatalf("expected %v, got %v", expected, *got)
			}
		})
	}
}
