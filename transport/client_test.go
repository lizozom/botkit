package transport

import (
	"strings"
	"testing"

	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

func phone(u string) types.JID { return types.JID{User: u, Server: types.DefaultUserServer} }
func lid(u string) types.JID   { return types.JID{User: u, Server: types.HiddenUserServer} }

// TestSelfIsAdmin_RecognizesSelfPresentAsLID mirrors the amit/whatsapp-mgr
// daily-audit incident (2026-07-02): the bot can appear as a group participant
// under its hidden LID identity instead of its phone number. selfIsAdmin must
// still recognize that participant as the bot — otherwise the bot silently
// loses admin status (and therefore gating) for that group.
func TestSelfIsAdmin_RecognizesSelfPresentAsLID(t *testing.T) {
	self := phone("972000000000")
	selfLID := lid("119988776655")
	info := &types.GroupInfo{
		Participants: []types.GroupParticipant{
			{JID: selfLID, LID: selfLID, IsSuperAdmin: true}, // bot, addressed only by its LID
		},
	}
	if !selfIsAdmin(info, self, selfLID) {
		t.Fatal("selfIsAdmin must recognize the bot when listed under its LID identity")
	}
}

func TestParticipantIsSelf_NoIdentityNeverMatches(t *testing.T) {
	// With no known self identity, nothing should match (fail-safe).
	p := types.GroupParticipant{JID: phone("972111111111")}
	if participantIsSelf(p, types.JID{}, types.JID{}) {
		t.Error("participantIsSelf must not match when self identity is unknown")
	}
}

func TestParticipantIsSelf_MatchesPhoneForm(t *testing.T) {
	self := phone("972222222222")
	p := types.GroupParticipant{JID: phone("972222222222")}
	if !participantIsSelf(p, self, types.JID{}) {
		t.Error("participantIsSelf must match the bot's phone-form JID")
	}
}

// A phone number and a LID are separate namespaces that are both just digits,
// so the same numeric User can appear in each as two different people. Matching
// on User alone made a stranger whose LID happens to equal the bot's phone
// number (or vice versa) read as the bot — skipping a real member from an audit,
// or flagging the bot as a stranger.
func TestParticipantIsSelf_SameUserDifferentServerIsNotSelf(t *testing.T) {
	self := phone("972333333333") // bot's phone-form identity
	// A stranger addressed by a LID whose numeric part collides with the phone.
	stranger := types.GroupParticipant{JID: lid("972333333333")}
	if participantIsSelf(stranger, self, types.JID{}) {
		t.Error("a LID must not match the bot's phone JID just because the digits coincide")
	}

	// And the mirror: bot known only by its LID, a stranger's phone collides.
	selfLID := lid("55554444")
	stranger2 := types.GroupParticipant{JID: phone("55554444")}
	if participantIsSelf(stranger2, types.JID{}, selfLID) {
		t.Error("a phone JID must not match the bot's LID just because the digits coincide")
	}
}

// Approving is the one call that actually lets someone into a group, so a
// refusal read as success strands them: callers record "admitted" and never
// reconsider.

func TestParticipantErrors_AllAccepted(t *testing.T) {
	results := []types.GroupParticipant{
		{JID: phone("972111111111")},
		{JID: phone("972222222222")}, // Error 0 = no code attached
	}
	if err := participantErrors(results); err != nil {
		t.Errorf("nobody was refused, want nil, got %v", err)
	}
}

func TestParticipantErrors_EmptyReply(t *testing.T) {
	if err := participantErrors(nil); err != nil {
		t.Errorf("nothing to report, want nil, got %v", err)
	}
}

func TestParticipantErrors_RefusalIsAnError(t *testing.T) {
	results := []types.GroupParticipant{{JID: phone("972333333333"), Error: 403}}
	err := participantErrors(results)
	if err == nil {
		t.Fatal("WhatsApp refused the participant (error 403) — that must never read as success")
	}
	if !strings.Contains(err.Error(), "972333333333") || !strings.Contains(err.Error(), "403") {
		t.Errorf("error should name who was refused and why, got: %v", err)
	}
}

func TestParticipantErrors_PartialRefusalNamesOnlyTheRefused(t *testing.T) {
	results := []types.GroupParticipant{
		{JID: phone("972444444444")},             // admitted
		{JID: phone("972555555555"), Error: 404}, // refused
	}
	err := participantErrors(results)
	if err == nil {
		t.Fatal("one participant in the batch was refused, want an error")
	}
	if strings.Contains(err.Error(), "972444444444") {
		t.Errorf("must not blame the participant who was admitted, got: %v", err)
	}
	if !strings.Contains(err.Error(), "972555555555") {
		t.Errorf("must name the refused participant, got: %v", err)
	}
}

func TestJoinedFrom_MapsGroupAndAdder(t *testing.T) {
	self := phone("972000000000")
	adderLID, adderPN := lid("555"), phone("972333333333")
	evt := &events.JoinedGroup{
		Reason:   "invite",
		Sender:   &adderLID,
		SenderPN: &adderPN,
		GroupInfo: types.GroupInfo{
			JID:       types.JID{User: "1203630000", Server: types.GroupServer},
			GroupName: types.GroupName{Name: "Class of 81"},
			Participants: []types.GroupParticipant{
				{JID: self, IsAdmin: true},
				{JID: adderPN},
			},
		},
	}
	got := joinedFrom(evt, self, types.JID{})
	if got.Name != "Class of 81" || got.JID != evt.JID || got.Members != 2 {
		t.Errorf("group fields not mapped: %+v", got)
	}
	if !got.IsAdmin || !got.ViaInvite {
		t.Errorf("want IsAdmin and ViaInvite true: %+v", got)
	}
	if got.AddedBy != "972333333333" {
		t.Errorf("AddedBy = %q, want the adder's phone", got.AddedBy)
	}
}

func TestJoinedFrom_UnresolvedAdderStaysEmpty(t *testing.T) {
	adderLID := lid("555")
	got := joinedFrom(&events.JoinedGroup{Sender: &adderLID}, phone("972000000000"), types.JID{})
	if got.AddedBy != "" {
		t.Errorf("AddedBy = %q, want empty for a bare LID", got.AddedBy)
	}
	if got.IsAdmin || got.ViaInvite {
		t.Errorf("want IsAdmin and ViaInvite false: %+v", got)
	}
}

func approvalReply(reqs ...waBinary.Node) *waBinary.Node {
	return &waBinary.Node{Tag: "iq", Content: []waBinary.Node{{
		Tag:     "membership_approval_requests",
		Content: reqs,
	}}}
}

func approvalReq(attrs waBinary.Attrs) waBinary.Node {
	return waBinary.Node{Tag: "membership_approval_request", Attrs: attrs}
}

// TestParsePendingRequests_ReadsPhoneNextToLID is the amit/whatsapp-mgr
// incident of 2026-12-03: ten strangers asked to join a 704-member group, each
// arrived as a hidden LID, and the bot could match none of them to the roster
// although a human admin saw their numbers in the app. The phone comes in the
// same reply, next to the LID.
func TestParsePendingRequests_ReadsPhoneNextToLID(t *testing.T) {
	resp := approvalReply(
		approvalReq(waBinary.Attrs{"jid": lid("111"), "phone_number": phone("972500000001"), "request_time": "1"}),
		approvalReq(waBinary.Attrs{"jid": lid("222"), "request_time": "2"}),
		approvalReq(waBinary.Attrs{"jid": phone("972500000003")}),
	)
	got, attrs, err := parsePendingRequests(resp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("want 3 requests, got %d", len(got))
	}
	if got[0].JID != lid("111") || got[0].Phone != phone("972500000001") {
		t.Errorf("first request: want LID 111 with its phone, got %+v", got[0])
	}
	if !got[1].Phone.IsEmpty() {
		t.Errorf("a request with no phone_number must carry no phone, got %v", got[1].Phone)
	}
	if got[2].JID != phone("972500000003") {
		t.Errorf("third request: want the phone-form jid, got %v", got[2].JID)
	}
	if want := "jid,phone_number,request_time"; strings.Join(attrs, ",") != want {
		t.Errorf("attr names: want %s, got %s", want, strings.Join(attrs, ","))
	}
}

func TestParsePendingRequests_SkipsRequestWithoutJID(t *testing.T) {
	resp := approvalReply(
		approvalReq(waBinary.Attrs{"phone_number": phone("972500000001")}),
		approvalReq(waBinary.Attrs{"jid": lid("222")}),
	)
	got, _, err := parsePendingRequests(resp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 1 || got[0].JID != lid("222") {
		t.Fatalf("want only the request that has a jid, got %+v", got)
	}
}

func TestParsePendingRequests_MissingListIsAnError(t *testing.T) {
	if _, _, err := parsePendingRequests(&waBinary.Node{Tag: "iq"}); err == nil {
		t.Fatal("a reply without the list element must be an error, not an empty list")
	}
	if _, _, err := parsePendingRequests(nil); err == nil {
		t.Fatal("a nil reply must be an error")
	}
}

func TestParsePendingRequests_EmptyListIsNoRequests(t *testing.T) {
	got, attrs, err := parsePendingRequests(approvalReply())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 0 || len(attrs) != 0 {
		t.Fatalf("want nothing, got %+v %v", got, attrs)
	}
}

// The diagnostic names must show anything nested inside a request, so a field
// WhatsApp adds there (a name, say) is noticed in the logs without logging values.
func TestParsePendingRequests_NamesNestedElements(t *testing.T) {
	withChild := approvalReq(waBinary.Attrs{"jid": lid("111")})
	withChild.Content = []waBinary.Node{{Tag: "profile", Attrs: waBinary.Attrs{"notify": "someone"}}}
	withBytes := approvalReq(waBinary.Attrs{"jid": lid("222")})
	withBytes.Content = []byte("x")

	_, names, err := parsePendingRequests(approvalReply(withChild, withBytes))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want := "#content,<profile>,<profile>@notify,jid"; strings.Join(names, ",") != want {
		t.Errorf("names: want %s, got %s", want, strings.Join(names, ","))
	}
}
