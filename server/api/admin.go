package api

import (
	cryptorand "crypto/rand"
	"net/http"
	"strconv"
	"strings"
	"time"

	"sync-center/server/app"
	"sync-center/server/config"
	"sync-center/server/core"
	"sync-center/server/httpx"
)

const sessionCookie = "session"

// authenticated 接受会话 cookie 或 Bearer 会话，便于脚本调用。
func (s *Server) authenticated(r *http.Request) bool {
	if cookie, err := r.Cookie(sessionCookie); err == nil && s.session.Valid(cookie.Value) {
		return true
	}
	if header := r.Header.Get("Authorization"); strings.HasPrefix(header, "Bearer ") {
		return s.session.Valid(strings.TrimPrefix(header, "Bearer "))
	}
	return false
}

func (s *Server) protected(handler http.HandlerFunc) http.Handler {
	return s.gate(s.apiGate, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.authenticated(r) {
			s.fail(w, r, errUnauthorized)
			return
		}
		handler(w, r)
	}))
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Password string `json:"password"`
	}
	// 先读完请求体再取槽位：坏 JSON 不需要进入恒定耗时的验证
	if err := httpx.DecodeJSON(w, r, 1<<14, &request); err != nil {
		s.fail(w, r, err)
		return
	}
	select {
	case s.authGate <- struct{}{}:
		defer func() { <-s.authGate }()
	case <-r.Context().Done():
		return
	case <-time.After(gateWait):
		s.fail(w, r, core.Fail(503, "BUSY", "app.error.login_busy"))
		return
	}
	started := time.Now()
	select {
	case s.argonGate <- struct{}{}:
	case <-r.Context().Done():
		return
	}
	valid := config.VerifySecret(s.config.AdminHash, request.Password)
	<-s.argonGate
	// 验证过快时补足到 1s + 0~200ms，避免用耗时区分口令对错。
	minimum := time.Second + jitter()
	if elapsed := time.Since(started); elapsed < minimum {
		time.Sleep(minimum - elapsed)
	}
	if !valid {
		s.fail(w, r, core.Fail(401, "UNAUTHORIZED", "app.error.password_wrong"))
		return
	}
	token, err := s.session.Issue()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/",
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
		MaxAge: int(core.SessionTTL / time.Second),
	})
	w.WriteHeader(http.StatusNoContent)
}

// jitter 返回 0 到 199 毫秒。
func jitter() time.Duration {
	var b [1]byte
	if _, err := cryptorand.Read(b[:]); err != nil {
		return 0
	}
	return time.Duration(b[0]%200) * time.Millisecond
}

func (s *Server) logout(w http.ResponseWriter, _ *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: "", Path: "/",
		HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1,
	})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) sessionState(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, map[string]bool{"authenticated": s.authenticated(r)})
}

func (s *Server) overview(w http.ResponseWriter, r *http.Request) {
	devices, lanes, snapshots, blobs, blobBytes, err := s.store.Usage()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"devices": devices, "lanes": lanes, "snapshots": snapshots,
		"blobs": blobs, "blobBytes": blobBytes,
		"activeGc": s.store.GCRunning(),
	})
}

type deviceSummary struct {
	DeviceID string `json:"deviceId"`
	PubKey   string `json:"pubkey"`
	Lanes    int    `json:"lanes"`
}

type laneSummary struct {
	Namespace string            `json:"namespace"`
	DeviceID  string            `json:"deviceId"`
	Ref       string            `json:"ref"`
	PubKey    string            `json:"pubkey"`
	Head      uint64            `json:"head"`
	Snapshots int               `json:"snapshots"`
	Bytes     int64             `json:"bytes"`
	Tags      map[string]uint64 `json:"tags"`
	CreatedAt int64             `json:"createdAt"`
	UpdatedAt int64             `json:"updatedAt"`
}

func (s *Server) summarize(lane app.Lane) (laneSummary, error) {
	metas, err := s.store.ListSnapshots(lane.Namespace, lane.DeviceID, 1<<20)
	if err != nil {
		return laneSummary{}, err
	}
	summary := laneSummary{
		Namespace: lane.Namespace, DeviceID: lane.DeviceID, Ref: lane.Ref(),
		PubKey: lane.PubKey, Head: lane.Head, Snapshots: len(metas), Tags: lane.Tags,
	}
	for _, meta := range metas {
		summary.Bytes += meta.TotalBytes
	}
	if len(metas) > 0 {
		summary.UpdatedAt = metas[0].CreatedAt
		summary.CreatedAt = metas[len(metas)-1].CreatedAt
	}
	return summary, nil
}

func (s *Server) listDevices(w http.ResponseWriter, r *http.Request) {
	lanes := s.store.Lanes()
	counts := make(map[string]int, len(lanes))
	for _, lane := range lanes {
		counts[lane.DeviceID]++
	}
	devices, err := s.store.Devices()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	summaries := make([]deviceSummary, 0, len(devices))
	for _, device := range devices {
		summaries = append(summaries, deviceSummary{
			DeviceID: device.DeviceID, PubKey: device.PubKey, Lanes: counts[device.DeviceID],
		})
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"devices": summaries})
}

func (s *Server) listLanes(w http.ResponseWriter, r *http.Request) {
	lanes := s.store.Lanes()
	summaries := make([]laneSummary, 0, len(lanes))
	for _, lane := range lanes {
		summary, err := s.summarize(lane)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		summaries = append(summaries, summary)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"lanes": summaries})
}

func (s *Server) laneDetail(w http.ResponseWriter, r *http.Request) {
	namespace, deviceID, ok := s.lanePath(w, r)
	if !ok {
		return
	}
	lane, exists := s.store.Lane(namespace, deviceID)
	if !exists {
		s.fail(w, r, app.ErrLaneUnknown)
		return
	}
	summary, err := s.summarize(lane)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	recent, err := s.store.ListSnapshots(namespace, deviceID, 10)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"lane": summary, "recent": recent})
}

func (s *Server) adminSnapshots(w http.ResponseWriter, r *http.Request) {
	namespace, deviceID, ok := s.lanePath(w, r)
	if !ok {
		return
	}
	if _, exists := s.store.Lane(namespace, deviceID); !exists {
		s.fail(w, r, app.ErrLaneUnknown)
		return
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 500 {
			s.fail(w, r, core.Fail(422, "BAD_REQUEST", "app.error.limit_1_500"))
			return
		}
		limit = parsed
	}
	metas, err := s.store.ListSnapshots(namespace, deviceID, limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"snapshots": metas})
}

func (s *Server) adminSnapshot(w http.ResponseWriter, r *http.Request) {
	namespace, deviceID, ok := s.lanePath(w, r)
	if !ok {
		return
	}
	seq, err := strconv.ParseUint(r.PathValue("seq"), 10, 64)
	if err != nil || seq == 0 {
		s.fail(w, r, app.ErrSnapshotAbsent)
		return
	}
	snapshot, err := s.store.ReadSnapshot(namespace, deviceID, seq)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, snapshotResponse{
		Seq: snapshot.Seq, CreatedAt: snapshot.CreatedAt, Parent: snapshot.Parent,
		TotalBytes: snapshot.TotalBytes, Files: snapshot.Files,
	})
}

func (s *Server) tag(w http.ResponseWriter, r *http.Request) {
	namespace, deviceID, ok := s.lanePath(w, r)
	if !ok {
		return
	}
	var request struct {
		Name string `json:"name"`
		Seq  uint64 `json:"seq"`
	}
	if err := httpx.DecodeJSON(w, r, 1<<16, &request); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.store.Tag(namespace, deviceID, request.Name, request.Seq); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) untag(w http.ResponseWriter, r *http.Request) {
	namespace, deviceID, ok := s.lanePath(w, r)
	if !ok {
		return
	}
	if err := s.store.Untag(namespace, deviceID, r.PathValue("name")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listBlobs(w http.ResponseWriter, r *http.Request) {
	offset, limit := 0, 100
	if raw := r.URL.Query().Get("offset"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed >= 0 {
			offset = parsed
		}
	}
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed >= 1 && parsed <= 500 {
			limit = parsed
		}
	}
	items, total, err := s.store.ListBlobs(offset, limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"blobs": items, "total": total, "offset": offset, "limit": limit,
	})
}

func (s *Server) collectGarbage(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	removed, err := s.store.Garbage(time.Hour)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"removed": removed, "durationMs": time.Since(started).Milliseconds(),
	})
}
