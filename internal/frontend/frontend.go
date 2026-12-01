// Package frontend serves a built single-page web frontend from the same
// origin as the API.
//
// The frontend is a tree of static files with an index.html at its root.
// Paths that name no file and look like client-side routes are answered
// with index.html.
package frontend

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
)

// indexFile is the page every client-side route is answered with.
const indexFile = "index.html"

// Options tunes how a frontend is served.
type Options struct {
	// ContentSecurityPolicy is sent with every response when set.
	ContentSecurityPolicy string
	// ImmutableDir names a top-level directory of content-hashed files,
	// served with an immutable Cache-Control.
	ImmutableDir string
}

// Handler serves the frontend built into dir. The directory is opened as an
// os.Root, so paths escaping it are not served.
func Handler(dir string, opts Options) (http.Handler, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("frontend directory %q: %w", dir, err)
	}

	site, err := HandlerFS(root.FS(), opts)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("frontend directory %q: %w", dir, err), root.Close())
	}

	return site, nil
}

// HandlerFS serves the frontend built into root.
func HandlerFS(root fs.FS, opts Options) (http.Handler, error) {
	if !HasIndex(root) {
		return nil, fmt.Errorf("no %s at its root", indexFile)
	}

	return &handler{root: root, files: http.FileServerFS(root), opts: opts}, nil
}

// HasIndex reports whether root has an index.html file.
func HasIndex(root fs.FS) bool {
	info, err := fs.Stat(root, indexFile)

	return err == nil && !info.IsDir()
}

// handler serves a frontend from root.
type handler struct {
	root  fs.FS
	files http.Handler
	opts  Options
}

// ServeHTTP serves one file, or index.html for a client-side route. Methods
// other than GET and HEAD are answered with 405.
func (h *handler) ServeHTTP(resp http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		resp.Header().Set("Allow", "GET, HEAD")
		http.Error(resp, "method not allowed", http.StatusMethodNotAllowed)

		return
	}

	setSecurityHeaders(resp.Header())

	if h.opts.ContentSecurityPolicy != "" {
		resp.Header().Set("Content-Security-Policy", h.opts.ContentSecurityPolicy)
	}

	switch h.resolve(req) {
	case servedIndex:
		h.serveIndex(resp, req)
	case servedFile:
		if h.immutable(req.URL.Path) {
			resp.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}

		h.files.ServeHTTP(resp, req)
	default:
		http.NotFound(resp, req)
	}
}

// What a request path resolves to.
const (
	servedNothing = iota
	servedFile
	servedIndex
)

// resolve decides how to answer a request: with the file its path names,
// with index.html, or not at all.
//
// index.html answers the root, directories, and missing paths that either
// have no extension or are requested as a page (navigation). Paths with a
// segment starting with a dot are never served as files.
func (h *handler) resolve(req *http.Request) int {
	navigation := wantsPage(req)

	name := strings.TrimPrefix(path.Clean("/"+req.URL.Path), "/")
	if name == "" || name == indexFile {
		return servedIndex
	}

	if hidden(name) {
		if navigation {
			return servedIndex
		}

		return servedNothing
	}

	return h.resolveName(name, navigation)
}

// resolveName is resolve for a name that may be served as a file.
func (h *handler) resolveName(name string, navigation bool) int {
	info, err := fs.Stat(h.root, name)

	switch {
	case err == nil && !info.IsDir():
		return servedFile
	case (err == nil || errors.Is(err, fs.ErrNotExist)) && (path.Ext(name) == "" || navigation):
		return servedIndex
	default:
		return servedNothing
	}
}

// hidden reports whether any segment of name starts with a dot.
func hidden(name string) bool {
	for segment := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(segment, ".") {
			return true
		}
	}

	return false
}

// immutable reports whether requestPath is inside Options.ImmutableDir.
func (h *handler) immutable(requestPath string) bool {
	if h.opts.ImmutableDir == "" {
		return false
	}

	return strings.HasPrefix(path.Clean("/"+requestPath), "/"+h.opts.ImmutableDir+"/")
}

// wantsPage reports whether the request accepts text/html.
func wantsPage(req *http.Request) bool {
	return strings.Contains(req.Header.Get("Accept"), "text/html")
}

// serveIndex answers with index.html and Cache-Control: no-cache.
func (h *handler) serveIndex(resp http.ResponseWriter, req *http.Request) {
	resp.Header().Set("Cache-Control", "no-cache")

	http.ServeFileFS(resp, req, h.root, indexFile)
}

// setSecurityHeaders sets the security headers every frontend response
// carries.
func setSecurityHeaders(header http.Header) {
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	header.Set("X-Frame-Options", "DENY")
}
