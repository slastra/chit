// Package server adds chit's sync routes to a PocketBase app. The route
// contract is in docs/design.md.
package server

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"

	"github.com/slastra/chit/internal/hlc"
	"github.com/slastra/chit/internal/protocol"
)

const maxOps = 1000

// Register mounts the routes under /api/chit, for signed-in users only,
// except joining with an invite (/api/chit/join), and sets up mail from
// the environment. Password resets are PocketBase's own routes, with
// chit's email.
func Register(app core.App) *Broker {
	b := NewBroker()
	app.OnBootstrap().BindFunc(func(e *core.BootstrapEvent) error {
		if err := e.Next(); err != nil {
			return err
		}
		return configureMail(e.App)
	})
	app.OnMailerRecordPasswordResetSend("users").BindFunc(resetMail)
	app.OnServe().BindFunc(func(se *core.ServeEvent) error {
		se.Router.BindFunc(mailForReset)
		// whoever holds an invite's link, signed in or not
		se.Router.GET("/api/chit/join/{token}", handleLookupInvite)
		se.Router.POST("/api/chit/join/{token}", func(e *core.RequestEvent) error { return handleAcceptInvite(e, b) })

		g := se.Router.Group("/api/chit")
		g.Bind(apis.RequireAuth("users"))
		g.POST("/ops", func(e *core.RequestEvent) error { return handleOps(e, b) })
		g.GET("/changes", handleChanges)
		g.GET("/snapshot", handleSnapshot)
		g.GET("/stream", func(e *core.RequestEvent) error { return handleStream(e, b) })
		g.POST("/notes/{id}/members", func(e *core.RequestEvent) error { return handleShare(e, b) })
		// uploads get their own body limit (PocketBase's default is 32 MB):
		// the largest attachment plus room for the multipart envelope
		g.POST("/notes/{id}/attachments", func(e *core.RequestEvent) error { return handleAttach(e, b) }).
			Unbind(apis.DefaultBodyLimitMiddlewareId).
			Bind(apis.BodyLimit(protocol.MaxAttachmentSize + 1<<20))
		// the same in pieces, which is what clients use
		g.POST("/notes/{id}/uploads", handleStartUpload)
		g.PATCH("/uploads/{id}", func(e *core.RequestEvent) error { return handleUploadPiece(e, b) }).
			Unbind(apis.DefaultBodyLimitMiddlewareId).
			Bind(apis.BodyLimit(protocol.MaxUploadChunk))
		g.DELETE("/notes/{id}/members/{user}", func(e *core.RequestEvent) error { return handleUnshare(e, b) })
		g.POST("/presence", func(e *core.RequestEvent) error { return handlePresence(e, b) })
		g.POST("/invites", func(e *core.RequestEvent) error { return handleInvite(e, b) })
		g.GET("/invites", handleInvites)
		g.GET("/preview", handlePreview)
		g.GET("/search", func(e *core.RequestEvent) error { return handleSearch(e, b) })
		g.GET("/features", func(e *core.RequestEvent) error { return handleFeatures(e, b) })
		g.GET("/suggestions", func(e *core.RequestEvent) error { return handleSuggestions(e, b) })
		g.POST("/suggestions/settings", handleSuggestionSettings)
		g.POST("/suggestions/{id}", handleAnswerSuggestion)
		g.DELETE("/invites/{id}", handleCancelInvite)
		go backfillVideos(se.App, b)
		go sweepUploads(se.App)
		b.enrich = startEnrichWorker(se.App, b)
		b.startLabeler()
		go backfillSearch(se.App, b)
		se.App.Cron().MustAdd("chitSweepUploads", "17 * * * *", func() { sweepUploads(se.App) })
		return se.Next()
	})
	return b
}

// deviceOf is the caller's device id from ?device= or the X-Chit-Device header.
func deviceOf(e *core.RequestEvent) string {
	d := e.Request.URL.Query().Get("device")
	if d == "" {
		d = e.Request.Header.Get("X-Chit-Device")
	}
	if !hlc.DeviceID(d) {
		return ""
	}
	return d
}

func handleOps(e *core.RequestEvent, b *Broker) error {
	var req protocol.OpsRequest
	if err := e.BindBody(&req); err != nil {
		return apis.NewBadRequestError("bad body", err)
	}
	if !hlc.DeviceID(req.Device) {
		return apis.NewBadRequestError("device must be 1-16 characters of a-z and 0-9", nil)
	}
	if len(req.Ops) > maxOps {
		return apis.NewBadRequestError("too many ops in one batch", nil)
	}
	resp, err := applyOps(e.App, e.Auth, req.Device, req.Ops, time.Now())
	if err != nil {
		return err
	}
	b.Notify()
	return e.JSON(http.StatusOK, resp)
}

func handleChanges(e *core.RequestEvent) error {
	since, _ := strconv.ParseInt(e.Request.URL.Query().Get("since"), 10, 64)
	resp, err := changesFor(e.App, e.Auth.Id, deviceOf(e), since)
	if err != nil {
		return err
	}
	return e.JSON(http.StatusOK, resp)
}

func handleSnapshot(e *core.RequestEvent) error {
	s, err := snapshot(e.App, e.Auth.Id)
	if err != nil {
		return err
	}
	return e.JSON(http.StatusOK, s)
}

func handleShare(e *core.RequestEvent, b *Broker) error {
	var req protocol.ShareRequest
	if err := e.BindBody(&req); err != nil {
		return apis.NewBadRequestError("bad body", err)
	}
	if req.Role == "" {
		req.Role = "editor"
	}
	seq, err := share(e.App, e.Auth, deviceOf(e), e.Request.PathValue("id"), req.User, req.Role)
	if err != nil {
		return mapErr(err)
	}
	b.Notify()
	return e.JSON(http.StatusOK, protocol.SeqResponse{Seq: seq})
}

func handleUnshare(e *core.RequestEvent, b *Broker) error {
	seq, err := unshare(e.App, e.Auth, deviceOf(e), e.Request.PathValue("id"), e.Request.PathValue("user"))
	if err != nil {
		return mapErr(err)
	}
	b.Notify()
	return e.JSON(http.StatusOK, protocol.SeqResponse{Seq: seq})
}

func mapErr(err error) error {
	switch {
	case errors.Is(err, errNotFound):
		return apis.NewNotFoundError("note or user not found", nil)
	case errors.Is(err, errNotAllowed):
		return apis.NewForbiddenError("you do not have permission for that on this note", nil)
	case errors.Is(err, errBadRequest):
		return apis.NewBadRequestError("bad share request", nil)
	}
	return err
}
