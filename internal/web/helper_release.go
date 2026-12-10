package web

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"strings"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/helperrelease"
)

// MacHelperControllerVersion identifies the controller binary that answers this
// request. Its build stamp is independent of guest enrollment compatibility.
var MacHelperControllerVersion = "development"

var macHelperUpdateImage = helperInstaller{"ShiftBox-Local-Helper.dmg", "application/x-apple-diskimage", "macOS"}

// Private release assets are immutable for the life of the controller. Verify
// the full image once when constructing the router, before advertising an offer.
func embeddedMacRelease(files fs.FS) helperrelease.Metadata {
	metadata := helperrelease.Metadata{ControllerVersion: MacHelperControllerVersion, HelperProtocols: &helperrelease.ProtocolRange{Min: 1, Max: 1}}
	if files == nil {
		return metadata
	}
	desc, err := files.Open("macos-helper-release.json")
	if err != nil {
		return metadata
	}
	defer desc.Close()
	data, err := io.ReadAll(io.LimitReader(desc, (32<<10)+1))
	var pkg helperrelease.Package
	if err != nil || len(data) > 32<<10 || json.Unmarshal(data, &pkg) != nil || pkg.Validate() != nil || pkg.SourceRevision == "" {
		return metadata
	}
	image, err := files.Open(macHelperUpdateImage.filename)
	if err != nil {
		return metadata
	}
	defer image.Close()
	digest := sha256.New()
	size, err := io.Copy(digest, io.LimitReader(image, pkg.SizeBytes+1))
	if err == nil && size == pkg.SizeBytes && strings.EqualFold(hex.EncodeToString(digest.Sum(nil)), pkg.SHA256) {
		metadata.Package = &pkg
	}
	return metadata
}

func (s workspaceSSH) macReleaseRead(files fs.FS, release helperrelease.Metadata, download bool) func(http.ResponseWriter, *http.Request, string) {
	return func(w http.ResponseWriter, r *http.Request, token string) {
		ctx := r.Context()
		err := database.Transaction(ctx, s.db, func(tx *sql.Tx) error {
			_, _, err := auth.NewStore(nil).HelperPrincipal(ctx, tx, token, s.now())
			return err
		})
		if errors.Is(err, auth.ErrHelperPolicy) {
			WriteProblem(w, RequestID(ctx), sshDenied)
			return
		}
		if err != nil {
			writeSSHProblem(w, r, err)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if download {
			if release.Package == nil {
				WriteProblem(w, RequestID(ctx), Problem{Status: http.StatusNotFound, Code: "ssh.helper_unavailable", Title: "The macOS helper update is unavailable"})
				return
			}
			serveFixedInstaller(w, r, files, macHelperUpdateImage)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(release)
	}
}
