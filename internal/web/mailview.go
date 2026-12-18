package web

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"strconv"
	"time"

	"maillens/internal/access"
	"maillens/internal/i18n"
	"maillens/internal/mailhtml"
	"maillens/internal/model"
	"maillens/internal/store"
)

const (
	// maxPictureBytes is the largest picture that is put into the document of a mail, and maxPicturesBytes all the pictures
	// of one document together: a document with its pictures in it must stay a size a browser shows without trouble.
	maxPictureBytes  = 8 << 20
	maxPicturesBytes = 24 << 20
)

// mailDocumentPolicy is what the browser enforces on the document of a mail, whatever the document says: no script, no
// request to anywhere, pictures only when they are inside the document (a data: address), styles that the document holds
// itself, and no form, no base address and no plug-in. The sandbox keeps the document from having an origin of its own
// that a script could use, and from navigating the page around it; links open in a new tab, which is a page of its own.
// Only a page of this site may frame it. The policy covers the document when it is opened on its own as well.
const mailDocumentPolicy = "default-src 'none'; img-src data:; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; " +
	"frame-ancestors 'self'; sandbox allow-popups allow-popups-to-escape-sandbox"

// setMailDocumentHeaders puts the headers of the document of a mail on a response. They replace those that every other
// page gets: that page may not be framed and this one may, by this site only.
func setMailDocumentHeaders(h http.Header) {
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", mailDocumentPolicy)
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "private, no-store")
}

// wantsDark says whether the document of a mail is asked for the dark page (?theme=dark): the page asks for it when it is in
// its dark theme and the person has not asked for the mail as it was written. Anything else is the white page.
func wantsDark(r *http.Request) bool { return r.URL.Query().Get("theme") == "dark" }

// frameNotice answers a request for the document of a mail with a small document of our own text (it is shown inside the
// frame, so the person sees what is wrong).
func frameNotice(w http.ResponseWriter, r *http.Request, status int, key string) {
	setMailDocumentHeaders(w.Header())
	w.WriteHeader(status)
	scheme, back, ink := "light", "#fff", "#667"
	if wantsDark(r) {
		scheme, back, ink = "dark", "#222", "#a9b0bd"
	}
	_, _ = fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><meta name="color-scheme" content="%s"><body style="margin:0;padding:12px 16px;background:%s;font:14px/1.45 'Segoe UI','Microsoft YaHei UI',Arial,sans-serif;color:%s">%s`,
		scheme, back, ink, html.EscapeString(i18n.T(r.Context(), key, nil)))
}

// messageHTML shows a message the way it looked in Outlook: its HTML, with the pictures that came with it put inside and
// everything that could run or load something taken out (internal/mailhtml). The answer is a document for the frame of the
// search page, with a policy of its own (mailDocumentPolicy). It follows the same rules as the message: a message outside
// the scope of the person is not found, exactly like one that does not exist.
func (s *Server) messageHTML(w http.ResponseWriter, r *http.Request, who access.Principal) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		frameNotice(w, r, http.StatusBadRequest, "err.bad_id")
		return
	}
	scope := who.Scope()
	if scope.Nothing() {
		frameNotice(w, r, http.StatusNotFound, "err.msg_not_found")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	doc, err := s.reader.MessageHTML(ctx, id, scope)
	switch {
	case errors.Is(err, store.ErrNotFound):
		frameNotice(w, r, http.StatusNotFound, "err.msg_not_found")
		return
	case err != nil:
		if r.Context().Err() == nil {
			s.log.Error("web request failed", "what", "message html", "ee", who.EE, "error", err)
		}
		frameNotice(w, r, http.StatusInternalServerError, "err.failed")
		return
	case doc.HTML == "":
		frameNotice(w, r, http.StatusNotFound, "err.html_none")
		return
	}

	number, _ := model.SplitID(id)
	res := mailhtml.Render(doc.HTML, mailhtml.Options{
		Dark:  wantsDark(r),
		Image: s.pictureLoader(s.files(number), doc.Inline),
		Notice: func(r2 mailhtml.Result) string {
			switch {
			case r2.Remote > 0 && r2.Missing > 0:
				return i18n.T(r.Context(), "doc.remote_blocked", nil) + " " + i18n.T(r.Context(), "doc.pictures_missing", i18n.P{"n": r2.Missing})
			case r2.Remote > 0:
				return i18n.T(r.Context(), "doc.remote_blocked", nil)
			case r2.Missing > 0:
				return i18n.T(r.Context(), "doc.pictures_missing", i18n.P{"n": r2.Missing})
			}
			return ""
		},
	})
	setMailDocumentHeaders(w.Header())
	_, _ = io.WriteString(w, res.Document)
}

// pictureLoader gives the renderer the pictures of a message from the attachment folder, by the references of its HTML. A
// picture that is not there, is too large, or is not a picture of a kind that may be shown is not given: the renderer then
// counts it as missing.
func (s *Server) pictureLoader(files AttachmentOpener, refs []model.InlineRef) func(string) (mailhtml.Image, bool) {
	byKey := make(map[string]model.InlineRef, len(refs))
	for _, ref := range refs {
		byKey[ref.ContentID] = ref
	}
	budget := int64(maxPicturesBytes)
	return func(key string) (mailhtml.Image, bool) {
		ref, ok := byKey[key]
		if !ok || files == nil {
			return mailhtml.Image{}, false
		}
		if size, there := files.Size(ref.UID); !there || size > maxPictureBytes || size > budget {
			return mailhtml.Image{}, false
		}
		f, err := files.File(ref.UID)
		if err != nil {
			return mailhtml.Image{}, false
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, maxPictureBytes+1))
		if err != nil || int64(len(data)) > maxPictureBytes || int64(len(data)) > budget {
			return mailhtml.Image{}, false
		}
		budget -= int64(len(data))
		return mailhtml.Image{Data: data}, true
	}
}
