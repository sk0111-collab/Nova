//go:build integration

package messaging_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/nova/nova/apps/api/internal/messaging"
)

func TestGroupLifecyclePermissionMatrixAndEvents(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	router, cfg, database := newTestRouter(t)
	ctx := context.Background()

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	emails := []string{
		"group-owner-" + suffix + "@example.test",
		"group-admin-" + suffix + "@example.test",
		"group-member-" + suffix + "@example.test",
		"group-leaver-" + suffix + "@example.test",
		"group-outsider-" + suffix + "@example.test",
	}
	users := make([]uuid.UUID, len(emails))
	for i, email := range emails {
		users[i] = seedConvUser(t, database, email, fmt.Sprintf("group_%s_%d", suffix, i))
	}
	t.Cleanup(func() {
		cleanupCtx := context.Background()
		_, _ = database.Pool.Exec(cleanupCtx, `
			DELETE FROM conversations WHERE created_by = ANY($1::uuid[])`, users)
		_, _ = database.Pool.Exec(cleanupCtx, `DELETE FROM users WHERE id = ANY($1::uuid[])`, users)
	})

	tokens := make([]string, len(emails))
	for i, email := range emails {
		tokens[i] = convLogin(t, router, cfg, email)
	}
	owner, admin, member, leaver, outsider := users[0], users[1], users[2], users[3], users[4]
	ownerToken, adminToken, memberToken, leaverToken, outsiderToken := tokens[0], tokens[1], tokens[2], tokens[3], tokens[4]

	created := convRequest(t, router, http.MethodPost, "/v1/conversations", ownerToken, map[string]any{
		"type":       "group",
		"name":       "Nova builders",
		"member_ids": []string{admin.String(), member.String()},
	})
	if created.Code != http.StatusCreated {
		t.Fatalf("create group status = %d (%s)", created.Code, created.Body.String())
	}
	group := decodeGroup(t, created.Body.Bytes())
	if group.Type != "group" || group.Name == nil || *group.Name != "Nova builders" {
		t.Fatalf("group shape = %#v", group)
	}
	if group.Role != "owner" || len(group.Members) != 3 {
		t.Fatalf("creator role/members = %q/%d", group.Role, len(group.Members))
	}
	if len(group.Events) != 3 {
		t.Fatalf("created group events = %d, want created + 2 member_added", len(group.Events))
	}
	typeCounts := map[string]int{}
	for _, event := range group.Events {
		typeCounts[event.Type]++
		if event.ActorUserID != owner.String() {
			t.Fatalf("event actor = %s, want owner", event.ActorUserID)
		}
	}
	if typeCounts["created"] != 1 || typeCounts["member_added"] != 2 {
		t.Fatalf("event types = %#v", typeCounts)
	}

	// BOLA: non-members cannot read or mutate the group.
	foreignPaths := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/v1/conversations/" + group.ID, nil},
		{http.MethodPatch, "/v1/conversations/" + group.ID, map[string]string{"name": "hijacked"}},
		{http.MethodPost, "/v1/conversations/" + group.ID + "/members", map[string]any{"user_ids": []string{outsider.String()}}},
		{http.MethodDelete, "/v1/conversations/" + group.ID + "/members/" + member.String(), nil},
		{http.MethodPatch, "/v1/conversations/" + group.ID + "/members/" + member.String(), map[string]string{"role": "admin"}},
	}
	for _, check := range foreignPaths {
		rec := convRequest(t, router, check.method, check.path, outsiderToken, check.body)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("outsider %s %s status = %d (%s)", check.method, check.path, rec.Code, rec.Body.String())
		}
	}
	malformed := convRequest(t, router, http.MethodPost, "/v1/conversations/not-a-uuid/members", ownerToken,
		map[string]any{"user_ids": []string{outsider.String()}})
	if malformed.Code != http.StatusNotFound {
		t.Fatalf("malformed group id status = %d (%s)", malformed.Code, malformed.Body.String())
	}

	// Members cannot manage; owner can promote an admin.
	deniedAdd := convRequest(t, router, http.MethodPost, "/v1/conversations/"+group.ID+"/members", memberToken,
		map[string]any{"user_ids": []string{leaver.String()}})
	if deniedAdd.Code != http.StatusForbidden {
		t.Fatalf("member add status = %d (%s)", deniedAdd.Code, deniedAdd.Body.String())
	}
	deniedRename := convRequest(t, router, http.MethodPatch, "/v1/conversations/"+group.ID, memberToken,
		map[string]string{"name": "not allowed"})
	if deniedRename.Code != http.StatusForbidden {
		t.Fatalf("member rename status = %d (%s)", deniedRename.Code, deniedRename.Body.String())
	}
	deniedRole := convRequest(t, router, http.MethodPatch, "/v1/conversations/"+group.ID+"/members/"+member.String(), memberToken,
		map[string]string{"role": "admin"})
	if deniedRole.Code != http.StatusForbidden {
		t.Fatalf("member role status = %d (%s)", deniedRole.Code, deniedRole.Body.String())
	}
	promote := convRequest(t, router, http.MethodPatch, "/v1/conversations/"+group.ID+"/members/"+admin.String(), ownerToken,
		map[string]string{"role": "admin"})
	if promote.Code != http.StatusOK {
		t.Fatalf("promote admin status = %d (%s)", promote.Code, promote.Body.String())
	}
	if promoted := decodeGroup(t, promote.Body.Bytes()); promoted.Events[0].Type != "role_changed" {
		t.Fatalf("promotion event = %#v", promoted.Events[0])
	}

	// Admin can rename and add members, but cannot manage roles or owners.
	renamed := convRequest(t, router, http.MethodPatch, "/v1/conversations/"+group.ID, adminToken,
		map[string]string{"name": "Nova group"})
	if renamed.Code != http.StatusOK {
		t.Fatalf("admin rename status = %d (%s)", renamed.Code, renamed.Body.String())
	}
	if name := decodeGroup(t, renamed.Body.Bytes()).Name; name == nil || *name != "Nova group" {
		t.Fatalf("renamed group name = %#v", name)
	}
	added := convRequest(t, router, http.MethodPost, "/v1/conversations/"+group.ID+"/members", adminToken,
		map[string]any{"user_ids": []string{leaver.String()}})
	if added.Code != http.StatusOK {
		t.Fatalf("admin add status = %d (%s)", added.Code, added.Body.String())
	}
	adminRole := convRequest(t, router, http.MethodPatch, "/v1/conversations/"+group.ID+"/members/"+member.String(), adminToken,
		map[string]string{"role": "admin"})
	if adminRole.Code != http.StatusForbidden {
		t.Fatalf("admin role change status = %d (%s)", adminRole.Code, adminRole.Body.String())
	}
	adminRemoveOwner := convRequest(t, router, http.MethodDelete,
		"/v1/conversations/"+group.ID+"/members/"+owner.String(), adminToken, nil)
	if adminRemoveOwner.Code != http.StatusForbidden {
		t.Fatalf("admin remove owner status = %d (%s)", adminRemoveOwner.Code, adminRemoveOwner.Body.String())
	}

	// The sole owner cannot leave. Promote another owner first, then self-leave.
	soleOwnerLeave := convRequest(t, router, http.MethodDelete,
		"/v1/conversations/"+group.ID+"/members/"+owner.String(), ownerToken, nil)
	if soleOwnerLeave.Code != http.StatusBadRequest {
		t.Fatalf("sole owner leave status = %d (%s)", soleOwnerLeave.Code, soleOwnerLeave.Body.String())
	}
	promoteSecondOwner := convRequest(t, router, http.MethodPatch,
		"/v1/conversations/"+group.ID+"/members/"+admin.String(), ownerToken,
		map[string]string{"role": "owner"})
	if promoteSecondOwner.Code != http.StatusOK {
		t.Fatalf("promote second owner status = %d (%s)", promoteSecondOwner.Code, promoteSecondOwner.Body.String())
	}
	leave := convRequest(t, router, http.MethodDelete,
		"/v1/conversations/"+group.ID+"/members/"+leaver.String(), leaverToken, nil)
	if leave.Code != http.StatusNoContent {
		t.Fatalf("self leave status = %d (%s)", leave.Code, leave.Body.String())
	}
	afterLeave := convRequest(t, router, http.MethodGet, "/v1/conversations/"+group.ID, leaverToken, nil)
	if afterLeave.Code != http.StatusNotFound {
		t.Fatalf("left member GET status = %d (%s)", afterLeave.Code, afterLeave.Body.String())
	}

	final := convRequest(t, router, http.MethodGet, "/v1/conversations/"+group.ID, memberToken, nil)
	if final.Code != http.StatusOK {
		t.Fatalf("final GET status = %d (%s)", final.Code, final.Body.String())
	}
	events := decodeGroup(t, final.Body.Bytes()).Events
	seen := map[string]int{}
	for _, event := range events {
		seen[event.Type]++
	}
	for _, eventType := range []string{"created", "member_added", "role_changed", "renamed", "member_left"} {
		if seen[eventType] < 1 {
			t.Fatalf("group events missing %s: %#v", eventType, seen)
		}
	}
	var eventCount int
	if err := database.Pool.QueryRow(ctx, `
		SELECT count(*) FROM group_events WHERE conversation_id = $1`, mustParseUUID(t, group.ID)).Scan(&eventCount); err != nil {
		t.Fatalf("count group events: %v", err)
	}
	// created + 2 initial adds + promotion + rename + admin add +
	// second-owner promotion + self-leave. Denied operations write no events.
	if eventCount != 8 {
		t.Fatalf("group event rows = %d, want 8", eventCount)
	}

	// A second group proves BOLA checks are scoped per conversation.
	other := convRequest(t, router, http.MethodPost, "/v1/conversations", outsiderToken, map[string]any{
		"type":       "group",
		"name":       "Other group",
		"member_ids": []string{member.String()},
	})
	if other.Code != http.StatusCreated {
		t.Fatalf("create other group status = %d (%s)", other.Code, other.Body.String())
	}
	otherGroup := decodeGroup(t, other.Body.Bytes())
	cross := convRequest(t, router, http.MethodPatch, "/v1/conversations/"+otherGroup.ID, adminToken,
		map[string]string{"name": "cross-group hijack"})
	if cross.Code != http.StatusNotFound {
		t.Fatalf("cross-group rename status = %d (%s)", cross.Code, cross.Body.String())
	}
}

func TestGroupMaximum256Members(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	router, cfg, database := newTestRouter(t)
	ctx := context.Background()

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	ownerEmail := "group-cap-owner-" + suffix + "@example.test"
	owner := seedConvUser(t, database, ownerEmail, "group_cap_owner_"+suffix)
	members := make([]uuid.UUID, messaging.MaxGroupMembers-1)
	usernames := make([]string, len(members))
	emails := make([]string, len(members))
	for i := range members {
		members[i] = uuid.New()
		usernames[i] = fmt.Sprintf("cap_%s_%03d", suffix, i)
		emails[i] = usernames[i] + "@example.test"
	}
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO users (id, email, username, email_verified_at)
		SELECT id, email, username, now()
		FROM unnest($1::uuid[], $2::text[], $3::text[]) AS u(id, email, username)`,
		members, emails, usernames); err != nil {
		t.Fatalf("bulk insert users: %v", err)
	}
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO user_profiles (user_id, display_name)
		SELECT id, 'Capacity Test' FROM unnest($1::uuid[]) AS ids(id)`, members); err != nil {
		t.Fatalf("bulk insert profiles: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx := context.Background()
		_, _ = database.Pool.Exec(cleanupCtx, `
			DELETE FROM conversations WHERE created_by = $1`, owner)
		_, _ = database.Pool.Exec(cleanupCtx, `DELETE FROM users WHERE id = ANY($1::uuid[])`, append(members, owner))
	})

	memberIDs := make([]string, len(members))
	for i, member := range members {
		memberIDs[i] = member.String()
	}
	token := convLogin(t, router, cfg, ownerEmail)
	created := convRequest(t, router, http.MethodPost, "/v1/conversations", token, map[string]any{
		"type":       "group",
		"name":       "Capacity group",
		"member_ids": memberIDs,
	})
	if created.Code != http.StatusCreated {
		t.Fatalf("256-member create status = %d (%s)", created.Code, created.Body.String())
	}
	group := decodeGroup(t, created.Body.Bytes())
	if len(group.Members) != messaging.MaxGroupMembers {
		t.Fatalf("group members = %d, want %d", len(group.Members), messaging.MaxGroupMembers)
	}
	if len(group.Events) != messaging.MaxGroupMembers {
		t.Fatalf("group events = %d, want %d", len(group.Events), messaging.MaxGroupMembers)
	}

	extra := seedConvUser(t, database, "group-cap-extra-"+suffix+"@example.test", "group_cap_extra_"+suffix)
	t.Cleanup(func() {
		_, _ = database.Pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, extra)
	})
	overflow := convRequest(t, router, http.MethodPost, "/v1/conversations/"+group.ID+"/members", token,
		map[string]any{"user_ids": []string{extra.String()}})
	if overflow.Code != http.StatusBadRequest {
		t.Fatalf("257th member status = %d (%s)", overflow.Code, overflow.Body.String())
	}
}

func decodeGroup(t *testing.T, body []byte) messaging.Conversation {
	t.Helper()
	var group messaging.Conversation
	if err := json.Unmarshal(body, &group); err != nil {
		t.Fatalf("decode group: %v", err)
	}
	return group
}

func mustParseUUID(t *testing.T, value string) uuid.UUID {
	t.Helper()
	parsed, err := uuid.Parse(value)
	if err != nil {
		t.Fatalf("parse uuid %q: %v", value, err)
	}
	return parsed
}
