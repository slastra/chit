package server

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/types"

	"github.com/slastra/chit/internal/protocol"
)

const (
	invitesCollection = "invites"
	// how long a link works
	inviteTTL = 7 * 24 * time.Hour
	// invites one member may make in a day: plenty for a household, and a
	// ceiling on the mail a stolen session could send
	invitesPerDay = 20
)

var (
	errTooMany  = errors.New("too many invites today")
	errBadEmail = errors.New("not an email address")
	errMember   = errors.New("already has an account")
)

// handleInvite invites someone by email. An email that already has an
// account just gets the note shared (when there is one). Otherwise a new
// invite is made, emailed when the server can send mail, and its link
// returned either way, for the inviter to pass on if the mail goes astray.
func handleInvite(e *core.RequestEvent, b *Broker) error {
	var req protocol.InviteRequest
	if err := e.BindBody(&req); err != nil {
		return apis.NewBadRequestError("bad body", err)
	}
	email, err := cleanEmail(req.Email)
	if err != nil {
		return apis.NewBadRequestError("That isn't an email address.", nil)
	}
	role := req.Role
	if role == "" {
		role = "editor"
	}
	if role != "editor" && role != "viewer" {
		return apis.NewBadRequestError("bad role", nil)
	}

	// someone already here: share, don't invite
	if u, err := e.App.FindAuthRecordByEmail("users", email); err == nil {
		if req.Note != "" && u.Id != e.Auth.Id {
			if _, err := share(e.App, e.Auth, deviceOf(e), req.Note, u.Id, role); err != nil {
				return mapErr(err)
			}
			b.Notify()
		}
		return e.JSON(http.StatusOK, protocol.InviteResponse{Existing: true, User: u.Id})
	}

	var noteTitle string
	if req.Note != "" {
		acc, note, err := noteAccess(e.App, e.Auth.Id, req.Note)
		if err != nil {
			return err
		}
		if note == nil || acc == noAccess || note.GetBool("deleted") {
			return mapErr(errNotFound)
		}
		if acc != isOwner {
			return mapErr(errNotAllowed)
		}
		noteTitle = note.GetString("title")
	}

	inv, token, err := makeInvite(e.App, e.Auth, email, req.Note, role)
	if errors.Is(err, errTooMany) {
		return apis.NewTooManyRequestsError("That's a lot of invites for one day. Try again tomorrow.", nil)
	}
	if err != nil {
		return err
	}
	link := publicURL(e) + "/invite/" + token
	emailed := false
	if mailReady(e.App) {
		if err := sendInvite(e.App, e.Auth, email, link, noteTitle); err != nil {
			e.App.Logger().Warn("invite email failed", "error", err)
		} else {
			emailed = true
		}
	}
	return e.JSON(http.StatusOK, protocol.InviteResponse{Link: link, Emailed: emailed, Invite: inviteOf(inv)})
}

// handleInvites lists the caller's pending invites.
func handleInvites(e *core.RequestEvent) error {
	var rows []*core.Record
	err := e.App.RecordQuery(invitesCollection).
		AndWhere(dbx.HashExp{"inviter": e.Auth.Id, "accepted": ""}).
		AndWhere(dbx.NewExp("expires > {:now}", dbx.Params{"now": types.NowDateTime().String()})).
		OrderBy("created DESC").All(&rows)
	if err != nil {
		return err
	}
	out := make([]protocol.Invite, 0, len(rows))
	for _, r := range rows {
		out = append(out, *inviteOf(r))
	}
	return e.JSON(http.StatusOK, out)
}

// handleCancelInvite withdraws one of the caller's invites.
func handleCancelInvite(e *core.RequestEvent) error {
	r, err := e.App.FindRecordById(invitesCollection, e.Request.PathValue("id"))
	if err != nil || r.GetString("inviter") != e.Auth.Id {
		return apis.NewNotFoundError("no such invite", nil)
	}
	if err := e.App.Delete(r); err != nil {
		return err
	}
	return e.NoContent(http.StatusNoContent)
}

// handleLookupInvite shows a pending invite to whoever holds its link.
func handleLookupInvite(e *core.RequestEvent) error {
	inv, err := findInvite(e.App, e.Request.PathValue("token"))
	if err != nil {
		return apis.NewNotFoundError("This invite has expired or was already used.", nil)
	}
	out := protocol.InviteLookup{
		Email:   inv.GetString("email"),
		Expires: inv.GetDateTime("expires").String(),
	}
	if u, err := e.App.FindRecordById("users", inv.GetString("inviter")); err == nil {
		out.Inviter = displayName(u)
	}
	if n := inv.GetString("note"); n != "" {
		if note, err := e.App.FindRecordById(protocol.Notes, n); err == nil && !note.GetBool("deleted") {
			out.Note = note.GetString("title")
		}
	}
	return e.JSON(http.StatusOK, out)
}

// handleAcceptInvite makes the account an invite was for, shares every
// note waiting on that email, and signs the new account in.
func handleAcceptInvite(e *core.RequestEvent, b *Broker) error {
	var req protocol.AcceptRequest
	if err := e.BindBody(&req); err != nil {
		return apis.NewBadRequestError("bad body", err)
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 100 {
		return apis.NewBadRequestError("Enter your name.", nil)
	}
	if len(req.Password) < 8 {
		return apis.NewBadRequestError("Use at least 8 characters for the password.", nil)
	}

	var user *core.Record
	err := e.App.RunInTransaction(func(tx core.App) error {
		inv, err := findInvite(tx, e.Request.PathValue("token"))
		if err != nil {
			return errNotFound
		}
		email := inv.GetString("email")
		if _, err := tx.FindAuthRecordByEmail("users", email); err == nil {
			return errMember
		}
		users, err := tx.FindCollectionByNameOrId("users")
		if err != nil {
			return err
		}
		user = core.NewRecord(users)
		user.SetEmail(email)
		user.SetPassword(req.Password)
		user.SetVerified(true)
		// the household's directory shows who's who by email
		user.SetEmailVisibility(true)
		user.Set("name", name)
		if err := tx.Save(user); err != nil {
			return err
		}

		// every invite to this email is spent; their notes are shared
		var pending []*core.Record
		if err := tx.RecordQuery(invitesCollection).
			AndWhere(dbx.NewExp("email = {:e} COLLATE NOCASE", dbx.Params{"e": email})).
			AndWhere(dbx.HashExp{"accepted": ""}).All(&pending); err != nil {
			return err
		}
		now := types.NowDateTime()
		for _, p := range pending {
			if p.GetDateTime("expires").Before(now) {
				continue
			}
			if n := p.GetString("note"); n != "" {
				if inviter, err := tx.FindRecordById("users", p.GetString("inviter")); err == nil {
					// a note since deleted or given away is skipped, not fatal
					if _, err := share(tx, inviter, "", n, user.Id, p.GetString("role")); err != nil {
						tx.Logger().Info("invite share skipped", "note", n, "error", err)
					}
				}
			}
			p.Set("accepted", now)
			p.Set("accepted_by", user.Id)
			if err := tx.Save(p); err != nil {
				return err
			}
		}
		return nil
	})
	switch {
	case errors.Is(err, errNotFound):
		return apis.NewNotFoundError("This invite has expired or was already used.", nil)
	case errors.Is(err, errMember):
		return apis.NewApiError(http.StatusConflict, "This email already has a chit account. Sign in instead.", nil)
	case err != nil:
		return apis.NewBadRequestError("Couldn't make the account.", err)
	}
	b.Notify()
	return apis.RecordAuthResponse(e, user, "password", nil)
}

// makeInvite stores a new invite and returns it with its token, which is
// kept nowhere else.
func makeInvite(app core.App, inviter *core.Record, email, note, role string) (*core.Record, string, error) {
	var since int
	err := app.DB().Select("COUNT(*)").From(invitesCollection).
		Where(dbx.HashExp{"inviter": inviter.Id}).
		AndWhere(dbx.NewExp("created > {:t}", dbx.Params{"t": types.NowDateTime().Add(-24 * time.Hour).String()})).
		Row(&since)
	if err != nil {
		return nil, "", err
	}
	if since >= invitesPerDay {
		return nil, "", errTooMany
	}
	col, err := app.FindCollectionByNameOrId(invitesCollection)
	if err != nil {
		return nil, "", err
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return nil, "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	r := core.NewRecord(col)
	r.Set("email", email)
	r.Set("token_hash", hashToken(token))
	r.Set("inviter", inviter.Id)
	r.Set("note", note)
	r.Set("role", role)
	r.Set("expires", types.NowDateTime().Add(inviteTTL))
	if err := app.Save(r); err != nil {
		return nil, "", err
	}
	return r, token, nil
}

// findInvite is the pending, unexpired invite a token belongs to.
func findInvite(app core.App, token string) (*core.Record, error) {
	if len(token) < 16 || len(token) > 64 {
		return nil, errNotFound
	}
	r, err := app.FindFirstRecordByFilter(invitesCollection,
		"token_hash = {:h} && accepted = '' && expires > @now", dbx.Params{"h": hashToken(token)})
	if err != nil {
		return nil, errNotFound
	}
	return r, nil
}

func hashToken(t string) string {
	sum := sha256.Sum256([]byte(t))
	return hex.EncodeToString(sum[:])
}

func cleanEmail(s string) (string, error) {
	a, err := mail.ParseAddress(strings.TrimSpace(s))
	if err != nil || a.Name != "" || !strings.Contains(a.Address, ".") {
		return "", errBadEmail
	}
	return strings.ToLower(a.Address), nil
}

func inviteOf(r *core.Record) *protocol.Invite {
	return &protocol.Invite{
		ID:      r.Id,
		Email:   r.GetString("email"),
		Note:    r.GetString("note"),
		Role:    r.GetString("role"),
		Expires: r.GetDateTime("expires").String(),
	}
}

func displayName(u *core.Record) string {
	if n := strings.TrimSpace(u.GetString("name")); n != "" {
		return n
	}
	return u.Email()
}
