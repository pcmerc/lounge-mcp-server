package chat

// Bringing a project in from a .zip: when a code session starts ("Start
// from: A .zip file"), or into a running one. The zip's files go through
// the same path as a folder sent from someone's computer (codeUpload): every
// name is cleaned and must stay inside /workspace, links and devices aren't
// copied, no folder on the way may lead outside, and there are limits on each
// file, on the number of files and in all (a zip bomb stops at them).
//
// Differences from a folder: a single folder wrapping everything (GitHub's
// "project-main/") is taken off (in a running session, only when the
// workspace has no folder of that name: there "src/" is part of the project); a .git folder is kept, so branches and
// history come along (when the session doesn't already have a repository of
// its own); and, in a session that already has files, the workspace is first
// saved in git under refs/lounge/… so the upload can be undone.

import (
	"archive/tar"
	"archive/zip"
	"context"
	"io"
	"strings"
	"time"

	"mcpserver/internal/sandbox"
)

// CodeUploadZip writes the files of the .zip at zipPath (a temporary file
// the caller removes) into the workspace.
func (s *Service) CodeUploadZip(ctx context.Context, convID, by, name, zipPath string, first bool) (CodeUploadResult, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return CodeUploadResult{}, inputErr("that isn't a .zip the Lounge can read")
	}
	defer zr.Close()
	if len(zr.File) > 2*maxSyncFiles {
		return CodeUploadResult{}, inputErr("that .zip has too many files (more than %d)", 2*maxSyncFiles)
	}
	root := zipRoot(zr.File)
	if root != "" && !first {
		// Into a running session: a folder the workspace already has (src/)
		// is part of the project, not a wrapper.
		cl, _, cs, err := s.codeUp(ctx, convID)
		if err != nil {
			return CodeUploadResult{}, err
		}
		out, err := cl.Exec(ctx, cs.ContainerID, sandbox.ExecSpec{Cmd: []string{"sh", "-c", `[ -e "/workspace/$1" ] && echo yes; true`, "sh", strings.TrimSuffix(root, "/")},
			Timeout: 30 * time.Second, Limit: 64})
		if err != nil {
			return CodeUploadResult{}, err
		}
		if strings.Contains(out.Output, "yes") {
			root = ""
		}
	}
	pr, pw := io.Pipe()
	skipped := 0
	done := make(chan struct{})
	go func() {
		defer close(done)
		tw := tar.NewWriter(pw)
		err := func() error {
			for _, f := range zr.File {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				n := strings.ReplaceAll(f.Name, "\\", "/")
				if f.FileInfo().IsDir() || strings.HasSuffix(n, "/") {
					continue
				}
				rel := strings.TrimPrefix(n, root)
				if strings.HasPrefix(rel, "__MACOSX/") {
					continue
				}
				// Links, devices and encrypted entries aren't copied.
				if !f.Mode().IsRegular() || f.Flags&0x1 != 0 || f.UncompressedSize64 > maxSyncFile {
					skipped++
					continue
				}
				rc, err := f.Open()
				if err != nil {
					skipped++
					continue
				}
				// Never more than the limit, whatever the zip says the size is.
				data, err := io.ReadAll(io.LimitReader(rc, maxSyncFile+1))
				rc.Close()
				if err != nil || len(data) > maxSyncFile {
					skipped++
					continue
				}
				mode := int64(0o644)
				if f.Mode()&0o100 != 0 {
					mode = 0o755
				}
				if err := tw.WriteHeader(&tar.Header{Name: rel, Mode: mode, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
					return err
				}
				if _, err := tw.Write(data); err != nil {
					return err
				}
			}
			return tw.Close()
		}()
		pw.CloseWithError(err)
	}()
	res, err := s.codeUpload(ctx, convID, by, pr, uploadOpts{from: "the .zip " + name, first: first, keepGit: true, snapshot: true})
	pr.CloseWithError(io.ErrClosedPipe) // stop reading the zip if the upload stopped early
	<-done
	res.Skipped += skipped
	return res, err
}

// zipRoot is the one folder everything in a zip is in ("project-main/"),
// or "".
func zipRoot(files []*zip.File) string {
	root := ""
	for _, f := range files {
		n := strings.ReplaceAll(f.Name, "\\", "/")
		top, _, found := strings.Cut(n, "/")
		if top == "__MACOSX" {
			continue
		}
		if !found || top == "" || top == "." || top == ".." || top == ".git" {
			return ""
		}
		if root == "" {
			root = top
		} else if top != root {
			return ""
		}
	}
	if root == "" {
		return ""
	}
	return root + "/"
}
