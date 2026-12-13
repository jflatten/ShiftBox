package proxy

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

// TestWorkbenchFavicons ensures IDE and repair tabs get the management icon
// without opening a guest stream, while preview apps retain their own icons.
func TestWorkbenchFavicons(t *testing.T) {
	const media = "/_static/src/browser/media/"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upstream.Close()
	open := func(ctx context.Context, _ string, _ int64, _ StreamHeader) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", upstream.Listener.Addr().String())
	}
	for _, service := range []string{"ide", "repair", "preview-3000"} {
		handler := tunnelProxy(open, "workspace", 1, service, "test")
		for _, icon := range []struct{ path, file, mime string }{
			{media + "favicon-dark-support.svg", "favicon.svg", "image/svg+xml"},
			{media + "favicon.ico", "favicon.ico", "image/x-icon"},
		} {
			want, err := os.ReadFile("../../ui/public/brand/" + icon.file)
			if err != nil {
				t.Fatal(err)
			}
			for _, method := range []string{"GET", "HEAD", "POST"} {
				r := httptest.NewRequest(method, icon.path+"?v=1", nil)
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				if service == "preview-3000" || method == "POST" {
					if w.Code != 204 {
						t.Errorf("tunnelProxy(%s, %s %s) = %d, want guest 204", service, method, icon.path, w.Code)
					}
					continue
				}
				if method == "HEAD" {
					want = nil
				}
				if w.Code != 200 || w.Header().Get("Content-Type") != icon.mime || !bytes.Equal(w.Body.Bytes(), want) {
					t.Errorf("tunnelProxy(%s, %s %s) = %d %q (%d bytes), want 200 %s (%d matching bytes)", service, method, icon.path, w.Code, w.Header().Get("Content-Type"), w.Body.Len(), icon.mime, len(want))
				}
			}
		}
	}
}
