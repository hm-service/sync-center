package api

import (
	"io"
	"net/http"
	"strconv"

	"sync-center/server/app"
	"sync-center/server/core"
	"sync-center/server/httpx"
)

type snapshotResponse struct {
	Seq        uint64      `json:"seq"`
	CreatedAt  int64       `json:"createdAt"`
	Parent     uint64      `json:"parent"`
	TotalBytes int64       `json:"totalBytes"`
	Files      []core.File `json:"files"`
}

type laneStateResponse struct {
	Namespace string            `json:"namespace"`
	DeviceID  string            `json:"deviceId"`
	Head      uint64            `json:"head"`
	Lane      string            `json:"lane"`
	Tags      map[string]uint64 `json:"tags"`
}

func (s *Server) laneState(w http.ResponseWriter, r *http.Request) {
	namespace, deviceID, ok := s.lanePath(w, r)
	if !ok {
		return
	}
	ident, ok := s.readAuth(w, r, namespace, deviceID)
	if !ok {
		return
	}
	if !s.requireDevice(w, r, deviceID, ident.Encoded()) {
		return
	}
	lane, exists := s.store.Lane(namespace, deviceID)
	state := laneStateResponse{
		Namespace: namespace, DeviceID: deviceID, Lane: namespace + "/" + deviceID,
		Tags: map[string]uint64{},
	}
	if exists {
		state.Head = lane.Head
		state.Tags = lane.Tags
	}
	httpx.JSON(w, http.StatusOK, state)
}
func (s *Server) listSnapshots(w http.ResponseWriter, r *http.Request) {
	namespace, deviceID, ok := s.lanePath(w, r)
	if !ok {
		return
	}
	if _, ok := s.readAuth(w, r, namespace, deviceID); !ok {
		return
	}
	lane, exists := s.store.Lane(namespace, deviceID)
	if !exists {
		httpx.JSON(w, http.StatusOK, map[string]any{"snapshots": []app.Meta{}})
		return
	}
	limit := 20
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 200 {
			s.fail(w, r, core.Fail(422, "BAD_REQUEST", "app.error.limit_1_200"))
			return
		}
		limit = parsed
	}
	metas, err := s.store.ListSnapshots(lane.Namespace, lane.DeviceID, limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"snapshots": metas})
}

// snapshot 读取指定快照；seq 为 latest 时取当前 head。
func (s *Server) snapshot(w http.ResponseWriter, r *http.Request) {
	namespace, deviceID, ok := s.lanePath(w, r)
	if !ok {
		return
	}
	if _, ok := s.readAuth(w, r, namespace, deviceID); !ok {
		return
	}
	lane, exists := s.store.Lane(namespace, deviceID)
	if !exists {
		s.fail(w, r, app.ErrSnapshotAbsent)
		return
	}
	if r.PathValue("seq") == "latest" {
		s.replySnapshot(w, r, lane, lane.Head)
		return
	}
	seq, err := strconv.ParseUint(r.PathValue("seq"), 10, 64)
	if err != nil || seq == 0 {
		s.fail(w, r, app.ErrSnapshotAbsent)
		return
	}
	s.replySnapshot(w, r, lane, seq)
}

func (s *Server) replySnapshot(w http.ResponseWriter, r *http.Request, lane app.Lane, seq uint64) {
	snapshot, err := s.store.ReadSnapshot(lane.Namespace, lane.DeviceID, seq)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, snapshotResponse{
		Seq: snapshot.Seq, CreatedAt: snapshot.CreatedAt, Parent: snapshot.Parent,
		TotalBytes: snapshot.TotalBytes, Files: snapshot.Files,
	})
}

func (s *Server) createSnapshot(w http.ResponseWriter, r *http.Request) {
	namespace, deviceID, ok := s.lanePath(w, r)
	if !ok {
		return
	}
	var request core.CommitRequest
	if err := httpx.DecodeJSON(w, r, snapshotBodyLimit, &request); err != nil {
		s.fail(w, r, err)
		return
	}
	message := core.ManifestMessage(namespace, deviceID, request.Nonce, request.Files)
	ident, ok := s.writeAuth(w, r, request.Nonce, message)
	if !ok {
		return
	}
	result, err := s.store.Commit(namespace, deviceID, ident.Encoded(), request)
	if err != nil {
		var protocol *app.Error
		if ok := asStoreError(err, &protocol); ok && protocol.Code == "REF_MOVED" {
			httpx.JSON(w, http.StatusPreconditionFailed, map[string]any{
				"code":   protocol.Code,
				"detail": s.messages.Text(language(r), protocol.Key, protocol.Args...),
				"head":   result.Head,
			})
			return
		}
		s.fail(w, r, err)
		return
	}
	status := http.StatusOK
	if result.Appended {
		status = http.StatusCreated
	}
	httpx.JSON(w, status, map[string]any{
		"seq": result.Seq, "createdAt": result.CreatedAt, "parent": result.Parent,
	})
}

func asStoreError(err error, target **app.Error) bool {
	if protocol, ok := err.(*app.Error); ok {
		*target = protocol
		return true
	}
	return false
}

func (s *Server) putBlob(w http.ResponseWriter, r *http.Request) {
	namespace, deviceID, ok := s.lanePath(w, r)
	if !ok {
		return
	}
	digest := r.PathValue("digest")
	if !isDigest(digest) {
		s.fail(w, r, core.Fail(422, "BLOB_MISMATCH", "app.error.digest_invalid"))
		return
	}
	nonce, err := strconv.ParseUint(r.Header.Get(headerNonce), 10, 64)
	if err != nil {
		s.fail(w, r, errMissingSignature)
		return
	}
	ident, ok := s.writeAuth(w, r, nonce, core.BlobMessage(namespace, deviceID, nonce, digest))
	if !ok {
		return
	}
	if !s.allowDeviceWrite(w, r, deviceID, ident.Encoded()) {
		return
	}
	if r.ContentLength > s.config.MaxBlob {
		s.fail(w, r, core.Fail(413, "TOO_LARGE", "app.error.blob_too_large"))
		return
	}
	if _, err := s.store.PutBlob(digest, r.Body, s.config.MaxBlob); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) headBlob(w http.ResponseWriter, r *http.Request) {
	namespace, deviceID, ok := s.lanePath(w, r)
	if !ok {
		return
	}
	if _, ok := s.readAuth(w, r, namespace, deviceID); !ok {
		return
	}
	if exists, size := s.store.HasBlob(r.PathValue("digest")); exists {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.WriteHeader(http.StatusNotFound)
}

func (s *Server) getBlob(w http.ResponseWriter, r *http.Request) {
	namespace, deviceID, ok := s.lanePath(w, r)
	if !ok {
		return
	}
	if _, ok := s.readAuth(w, r, namespace, deviceID); !ok {
		return
	}
	file, size, err := s.store.OpenBlob(r.PathValue("digest"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, file)
}

func isDigest(text string) bool {
	if len(text) != 64 {
		return false
	}
	for _, r := range text {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}
