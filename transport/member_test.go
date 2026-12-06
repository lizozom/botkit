package transport

import (
	"context"
	"testing"

	"go.mau.fi/whatsmeow/types"
)

func jid(user, server string) types.JID { return types.JID{User: user, Server: server} }

// sameJID is the identity rule behind both self-detection and the webauth
// membership check. The namespace-collision cases are the ones that matter: a
// LID and a phone number are both numeric, so a User-only comparison would let
// a stranger authenticate as a member whose phone happens to equal their LID.
func TestSameJID(t *testing.T) {
	cases := []struct {
		name string
		a, b types.JID
		want bool
	}{
		{"identical phone JIDs", jid("972500000001", types.DefaultUserServer), jid("972500000001", types.DefaultUserServer), true},
		{"identical LIDs", jid("11223344", types.HiddenUserServer), jid("11223344", types.HiddenUserServer), true},
		{"same digits, LID vs phone", jid("972500000001", types.HiddenUserServer), jid("972500000001", types.DefaultUserServer), false},
		{"same digits, phone vs LID", jid("972500000001", types.DefaultUserServer), jid("972500000001", types.HiddenUserServer), false},
		{"different users, same server", jid("972500000001", types.DefaultUserServer), jid("972500000000", types.DefaultUserServer), false},
		{"empty vs empty", types.JID{}, types.JID{}, false},
		{"empty vs real", types.JID{}, jid("972500000001", types.DefaultUserServer), false},
		{"real vs empty", jid("972500000001", types.DefaultUserServer), types.JID{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sameJID(tc.a, tc.b); got != tc.want {
				t.Errorf("sameJID(%v, %v) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}
}

func TestDisplayName(t *testing.T) {
	cases := []struct {
		name string
		info types.ContactInfo
		want string
	}{
		{"push name wins", types.ContactInfo{PushName: "Dana", FullName: "Dana Levi", BusinessName: "Dana Ltd"}, "Dana"},
		{"falls back to address-book name", types.ContactInfo{FullName: "Dana Levi", BusinessName: "Dana Ltd"}, "Dana Levi"},
		{"falls back to business name", types.ContactInfo{BusinessName: "Dana Ltd"}, "Dana Ltd"},
		{"blank push name is no name", types.ContactInfo{PushName: "  ", FullName: "Dana Levi"}, "Dana Levi"},
		{"trims", types.ContactInfo{PushName: " Dana "}, "Dana"},
		{"unknown contact", types.ContactInfo{}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := displayName(tc.info); got != tc.want {
				t.Errorf("displayName = %q, want %q", got, tc.want)
			}
		})
	}
}

// A contact is filed under whichever identity WhatsApp met the person by, so a
// member's name must be found under any of them — and a LID must never pick up
// the name of a phone number with the same digits.
func TestMemberName(t *testing.T) {
	lid := jid("11223344", types.HiddenUserServer)
	pn := jid("972500000001", types.DefaultUserServer)
	store := map[types.JID]types.ContactInfo{
		pn:                                       {PushName: "Dana"},
		jid("11223344", types.DefaultUserServer): {PushName: "Someone Else"},
	}
	var asked []types.JID
	lookup := func(_ context.Context, id types.JID) types.ContactInfo {
		asked = append(asked, id)
		return store[id]
	}

	if got := memberName(context.Background(), lookup, lid, lid, types.JID{}, pn); got != "Dana" {
		t.Errorf("memberName = %q, want %q", got, "Dana")
	}
	if len(asked) != 2 {
		t.Errorf("looked up %v, want each distinct non-empty identity once", asked)
	}
	if got := memberName(context.Background(), lookup, lid); got != "" {
		t.Errorf("memberName for an unknown LID = %q, want empty", got)
	}
	if got := memberName(context.Background(), lookup); got != "" {
		t.Errorf("memberName with no identities = %q, want empty", got)
	}
}
