package clientui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"yourdesk/internal/settingsfile"
)

const updateInterval = 12 * time.Hour
const maxUpdateSize int64 = 2 << 30

type releaseAsset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"`
}
type updateStatus struct {
	Prerelease       bool                `json:"prerelease,omitempty"`
	AutomaticInstall bool                `json:"automaticInstall"`
	InstallAt        int64               `json:"installAt"`
	Available        bool                `json:"available"`
	Version          string              `json:"version"`
	Message          string              `json:"message"`
	CheckedAt        time.Time           `json:"checkedAt"`
	NotifiedVersion  string              `json:"notifiedVersion"`
	Asset            releaseAsset        `json:"asset"`
	Notes            map[string][]string `json:"notes,omitempty"`
	NotesVersion     string              `json:"notesVersion,omitempty"`
	ShowNotes        bool                `json:"showNotes,omitempty"`
	NotesTest        bool                `json:"notesTest,omitempty"`
	Downloading      bool                `json:"downloading"`
	DownloadBytes    int64               `json:"downloadBytes"`
	DownloadPath     string              `json:"downloadPath"`
	DownloadError    string              `json:"downloadError"`
	OpenError        string              `json:"openError"`
	Opening          bool                `json:"opening"`
	LocalExtension   string              `json:"localExtension,omitempty"`
	Local            *localUpdateStatus  `json:"local,omitempty"`
}
type updateManager struct {
	openPackage func(context.Context, string) error
	decision    chan bool
	downloads   sync.WaitGroup
	mu          sync.Mutex
	checkMu     sync.Mutex
	state       updateStatus
	path        string
	ctx         context.Context
	notify      chan struct{}
	forceUpdate bool
	local       *localUpdate
}

func newUpdateManager(ctx context.Context, dir string) *updateManager {
	u := &updateManager{ctx: ctx, path: filepath.Join(dir, "updates.json"), notify: make(chan struct{}, 1), openPackage: openUpdatePackage}
	// 本機啟動器每次從下載前開始，且不讀寫正式更新紀錄。
	u.forceUpdate = os.Getenv("YOURDESK_TEST_UPDATE") == "1"
	if os.Getenv("YOURDESK_TEST_UPDATE_NOTES") == "1" {
		u.forceUpdate = true
		u.state = updateStatus{
			Version:   currentVersion(),
			Notes:     map[string][]string{"zh-Hant": {"這是更新完成後顯示的更新重點。", "最多顯示三項內容。"}, "en": {"These highlights appear after the update completes.", "Up to three items are shown."}, "ja": {"更新完了後に表示される更新内容です。", "最大3項目を表示します。"}, "ko": {"업데이트 완료 후 표시되는 주요 내용입니다.", "최대 3개 항목을 표시합니다."}},
			ShowNotes: true,
			NotesTest: true,
		}
		return u
	}
	if u.forceUpdate {
		return u
	}
	if data, err := os.ReadFile(u.path); err == nil {
		if err = json.Unmarshal(data, &u.state); err != nil {
			slog.Warn("更新設定讀取失敗", "error", err)
			u.state = updateStatus{}
		}
	}
	localNotes := readLocalReleaseNotes()
	u.state.Local = nil // 本地暫存工作不跨啟動沿用。
	u.state.Downloading = false
	u.state.InstallAt = 0
	u.state.Opening = false
	if u.state.DownloadPath == "" {
		u.state.DownloadBytes = 0
	} else {
		u.state.DownloadBytes = u.state.Asset.Size
	}
	// 安裝新版本後，將上一版下載的更新重點留給新版首次啟動顯示一次。
	showNotes := ((u.state.Available && versionKey(u.state.Version) == versionKey(currentVersion())) || (u.state.ShowNotes && versionKey(u.state.NotesVersion) == versionKey(currentVersion()))) && (len(localNotes) > 0 || len(u.state.Notes) > 0)
	if showNotes && len(localNotes) > 0 {
		u.state.Notes = localNotes
	}
	u.state.Available = versionKey(u.state.Version) != "" && versionKey(currentVersion()) != "" && versionKey(u.state.Version) > versionKey(currentVersion())
	u.state.ShowNotes = showNotes
	if showNotes {
		u.state.NotesVersion = currentVersion()
	}
	return u
}

func readLocalReleaseNotes() map[string][]string {
	executable, err := os.Executable()
	if err != nil {
		return nil
	}
	notes := make(map[string][]string)
	for _, language := range []string{"zh-Hant", "en", "ja", "ko"} {
		for _, dir := range []string{filepath.Dir(executable), filepath.Join(filepath.Dir(executable), "..", "Resources")} {
			data, err := os.ReadFile(filepath.Join(dir, "release_"+language+".note"))
			if err != nil {
				continue
			}
			for _, line := range strings.Split(string(data), "\n") {
				line = strings.TrimSpace(line)
				if line != "" && len(notes[language]) < 3 {
					notes[language] = append(notes[language], line)
				}
			}
			break
		}
	}
	if len(notes) == 0 {
		return nil
	}
	return notes
}
func automaticUpdateSupported(system, name string) bool {
	name = strings.ToLower(name)
	return (system == "darwin" && strings.HasSuffix(name, ".dmg")) || (system == "windows" && (strings.HasSuffix(name, "-setup.exe") || strings.HasSuffix(name, "-portable.zip")))
}

func (u *updateManager) snapshotLocked() updateStatus {
	state := u.state
	// 能力依目前平台／套件推導，不信任上一版寫入的狀態。
	state.AutomaticInstall = automaticUpdateSupported(runtime.GOOS, state.Asset.Name)
	state.LocalExtension = localUpdateExtension(runtime.GOOS)
	if u.local != nil {
		local := u.local.status
		state.Local = &local
	}
	return state
}
func (u *updateManager) snapshot() updateStatus {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.snapshotLocked()
}
func (u *updateManager) saveLocked() {
	if u.forceUpdate {
		return
	}
	if err := settingsfile.Save(u.path, u.state); err != nil {
		slog.Warn("更新狀態保存失敗", "error", err)
	}
}
func (u *updateManager) notifyPending() {
	state := u.snapshot()
	if !state.Prerelease && state.Available && state.Version != state.NotifiedVersion {
		select {
		case u.notify <- struct{}{}:
		default:
		}
	}
}
func (u *updateManager) run() {
	// 測試模式只由手動檢查觸發，啟動與背景排程不顯示更新提示。
	if u.forceUpdate {
		<-u.ctx.Done()
		return
	}
	u.notifyPending()
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		state := u.snapshot()
		if state.CheckedAt.IsZero() || time.Since(state.CheckedAt) >= updateInterval || state.CheckedAt.After(time.Now()) {
			u.check(u.ctx, false)
			u.notifyPending()
		}
		select {
		case <-u.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func (u *updateManager) check(ctx context.Context, manual bool, force ...bool) updateStatus {
	return u.checkChannel(ctx, manual, len(force) > 0 && force[0], false)
}

func (u *updateManager) checkChannel(ctx context.Context, manual, force, prerelease bool) updateStatus {
	u.checkMu.Lock()
	defer u.checkMu.Unlock()
	if state := u.snapshot(); state.Downloading || state.Opening || state.InstallAt > 0 || localUpdateBusy(state.Local) || (!manual && state.Prerelease && state.Available && time.Since(state.CheckedAt) < updateInterval) {
		return state
	}
	result, err := fetchReleaseChannel(ctx, prerelease)
	if err == nil && manual && !prerelease && (u.forceUpdate || force) && validReleaseAsset(result.Asset) {
		result.Available = true
		result.Message = "更新流程測試：可下載目前的正式版本。"
	}
	u.mu.Lock()
	if u.state.Downloading || u.state.Opening || u.state.InstallAt > 0 || u.localBusyLocked() {
		state := u.snapshotLocked()
		u.mu.Unlock()
		return state
	}
	u.state.CheckedAt = time.Now()
	if err != nil {
		u.state.Message = err.Error()
		if prerelease {
			u.state.Prerelease = true
			u.state.Version = ""
			u.state.DownloadError, u.state.OpenError = "", ""
			u.state.Available = false
			u.state.Asset = releaseAsset{}
			u.state.DownloadPath = ""
		}
	} else {
		// 版本或資產變更時，不沿用上一版的下載狀態。
		if u.state.Version != result.Version || u.state.Asset != result.Asset {
			u.state.DownloadPath, u.state.DownloadError, u.state.OpenError = "", "", ""
			u.state.DownloadBytes = 0
		}
		// 尚未確認的已安裝版本重點不能被背景更新檢查覆蓋。
		if !u.state.ShowNotes {
			u.state.Notes = result.Notes
		}
		u.state.Prerelease = prerelease
		u.state.Available, u.state.Version, u.state.Asset, u.state.Message = result.Available, result.Version, result.Asset, result.Message
	}
	u.saveLocked()
	state := u.snapshotLocked()
	u.mu.Unlock()
	return state
}

type githubRelease struct {
	Tag         string         `json:"tag_name"`
	Name        string         `json:"name"`
	Draft       bool           `json:"draft"`
	Prerelease  bool           `json:"prerelease"`
	PublishedAt time.Time      `json:"published_at"`
	Assets      []releaseAsset `json:"assets"`
}

func fetchReleaseChannel(ctx context.Context, prerelease bool) (updateStatus, error) {
	var result updateStatus
	result.Prerelease = prerelease
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var release githubRelease
	for page := 1; ; page++ {
		endpoint := "https://api.github.com/repos/VaderChen/YourDesk/releases/latest"
		if prerelease {
			endpoint = fmt.Sprintf("https://api.github.com/repos/VaderChen/YourDesk/releases?per_page=100&page=%d", page)
		}
		request, err := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
		if err != nil {
			return result, err
		}
		request.Header.Set("Accept", "application/vnd.github+json")
		request.Header.Set("User-Agent", "YourDesk")
		response, err := (&http.Client{Timeout: 8 * time.Second}).Do(request)
		if err != nil {
			return result, fmt.Errorf("無法連線 GitHub，請稍後重試。")
		}
		if response.StatusCode == 404 {
			response.Body.Close()
			break
		}
		if response.StatusCode != 200 {
			response.Body.Close()
			return result, fmt.Errorf("GitHub 暫時無法提供更新資訊，請稍後重試。")
		}
		var releases []githubRelease
		decoder := json.NewDecoder(io.LimitReader(response.Body, 8<<20))
		if prerelease {
			err = decoder.Decode(&releases)
		} else {
			err = decoder.Decode(&release)
		}
		response.Body.Close()
		if err != nil {
			return result, fmt.Errorf("無法讀取更新資訊。")
		}
		if !prerelease {
			break
		}
		for _, candidate := range releases {
			if !candidate.Draft && candidate.Prerelease && (release.Tag == "" || candidate.PublishedAt.After(release.PublishedAt)) {
				release = candidate
			}
		}
		if len(releases) < 100 {
			break
		}
	}
	if release.Tag == "" || release.Draft || release.Prerelease != prerelease {
		result.Message = "目前沒有可取得的正式發行版本。"
		if prerelease {
			result.Message = "目前沒有可取得的測試版本。"
		}
		return result, nil
	}
	result.Version = release.Tag
	if versionKey(result.Version) == "" {
		result.Version = release.Name
	}
	if versionKey(result.Version) == "" || versionKey(currentVersion()) == "" {
		result.Message = "發行版本格式無法比較，請前往下載頁確認。"
		return result, nil
	}
	result.Available = prerelease || versionKey(result.Version) > versionKey(currentVersion())
	result.Message = "目前已是最新版本。"
	if result.Available {
		result.Message = "發現新版本，可前往下載。"
	}
	if prerelease {
		result.Message = "測試版本可能尚未穩定，請確認後安裝。"
	}
	if result.Available {
		result.Notes = fetchReleaseNotes(ctx, release.Assets)
	}
	system := runtime.GOOS
	// Windows 公開發行優先使用 Portable；保留舊 ZIP 與 Installer 的相容性。
	extensions := []string{"-setup.exe", ".zip"}
	if system == "windows" {
		extensions = []string{"-portable.zip", ".zip", "-setup.exe"}
	}
	if system == "darwin" {
		system = "macos"
		extensions = []string{".dmg"}
	}
	// 對外採 x64，保留舊 amd64 套件的相容性；各架構共用相同封裝優先順序。
	architectures := []string{runtime.GOARCH}
	if runtime.GOARCH == "amd64" {
		architectures = []string{"x64", "amd64"}
	}
	for _, ext := range extensions {
		for _, architecture := range architectures {
			suffix := "-" + system + "-" + architecture + ext
			for _, asset := range release.Assets {
				if strings.HasPrefix(asset.Name, "YourDesk-") && strings.HasSuffix(asset.Name, suffix) && validReleaseAsset(asset) {
					result.Asset = asset
					break
				}
			}
			if result.Asset.URL != "" {
				break
			}
		}
		if result.Asset.URL != "" {
			break
		}
	}
	if result.Available && result.Asset.URL == "" {
		result.Message = "新版尚未提供此系統的安裝包。"
	}
	return result, nil
}

func fetchReleaseNotes(ctx context.Context, assets []releaseAsset) map[string][]string {
	notes := make(map[string][]string)
	for _, language := range []string{"zh-Hant", "en", "ja", "ko"} {
		name := "release_" + language + ".note"
		for _, asset := range assets {
			if asset.Name != name || !validReleaseAsset(asset) || asset.Size > 64*1024 {
				continue
			}
			request, err := http.NewRequestWithContext(ctx, "GET", asset.URL, nil)
			if err != nil {
				break
			}
			request.Header.Set("User-Agent", "YourDesk")
			response, err := (&http.Client{Timeout: 8 * time.Second}).Do(request)
			if err != nil {
				break
			}
			data, readErr := io.ReadAll(io.LimitReader(response.Body, 64*1024+1))
			response.Body.Close()
			if readErr != nil || response.StatusCode != http.StatusOK || int64(len(data)) > 64*1024 {
				break
			}
			lines := make([]string, 0, 3)
			for _, line := range strings.Split(string(data), "\n") {
				line = strings.TrimSpace(line)
				if line != "" && len(lines) < 3 {
					lines = append(lines, line)
				}
			}
			if len(lines) > 0 {
				notes[language] = lines
			}
			break
		}
	}
	return notes
}

func validReleaseAsset(asset releaseAsset) bool {
	parsed, err := url.Parse(asset.URL)
	return err == nil && parsed.Scheme == "https" && parsed.Host == "github.com" && parsed.User == nil && strings.HasPrefix(parsed.Path, "/VaderChen/YourDesk/releases/download/") && asset.Name != "" && filepath.Base(asset.Name) == asset.Name && !strings.ContainsAny(asset.Name, "/\\:") && asset.Size > 0 && asset.Size <= maxUpdateSize
}

// 下載驗證完成後交給獨立更新程序；準備成功才結束 APP。
func (u *updateManager) startDownload(onOpened func()) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.ctx.Err() != nil {
		return fmt.Errorf("下載失敗，請稍後重試。")
	}
	if u.localBusyLocked() {
		return fmt.Errorf("請先完成或取消本地更新。")
	}
	if u.decision != nil {
		return nil
	}
	if u.state.Downloading || u.state.Opening {
		return nil
	}
	asset := u.state.Asset
	if !u.state.Available || !validReleaseAsset(asset) {
		return fmt.Errorf("新版尚未提供此系統的安裝包。")
	}
	path := u.state.DownloadPath
	u.state.Downloading = path == ""
	if path == "" {
		u.state.DownloadBytes = 0
	} else {
		u.state.DownloadBytes = asset.Size
	}
	u.state.Opening = path != ""
	u.state.DownloadError, u.state.OpenError = "", ""
	u.state.NotifiedVersion = u.state.Version
	u.saveLocked()
	u.downloads.Add(1)
	go func() {
		defer u.downloads.Done()
		var err error
		if path == "" {
			path, err = downloadRelease(u.ctx, asset, func(n int64) {
				u.mu.Lock()
				u.state.DownloadBytes = min(n, asset.Size)
				u.mu.Unlock()
			})
		} else {
			err = verifyDownloadedRelease(path, asset)
			if err != nil {
				path = ""
			}
		}
		u.mu.Lock()
		u.state.Downloading = false
		u.state.DownloadPath = path
		u.state.Opening = err == nil
		if err != nil {
			u.state.DownloadError = err.Error()
		}
		u.saveLocked()
		u.mu.Unlock()
		if err != nil {
			return
		}
		if !automaticUpdateSupported(runtime.GOOS, asset.Name) {
			// 舊式 ZIP 或其他不支援的封裝僅開啟下載檔案。
			err = u.openPackage(u.ctx, path)
			u.mu.Lock()
			u.state.Opening = false
			if err != nil {
				u.state.OpenError = "無法開啟下載檔案：" + err.Error()
			}
			u.saveLocked()
			u.mu.Unlock()
			return
		}
		{
			u.mu.Lock()
			u.state.Opening = false
			u.state.InstallAt = time.Now().Add(10 * time.Second).UnixMilli()
			decision := make(chan bool, 1)
			u.decision = decision
			u.mu.Unlock()
			timer := time.NewTimer(10 * time.Second)
			install := true
			select {
			case install = <-decision:
			case <-timer.C:
			case <-u.ctx.Done():
				install = false
			}
			timer.Stop()
			u.mu.Lock()
			// 倒數到期同時收到取消時，優先採用使用者決定。
			select {
			case install = <-decision:
			default:
			}
			u.decision = nil
			u.state.InstallAt = 0
			u.state.Opening = install
			u.saveLocked()
			u.mu.Unlock()
			if !install {
				return
			}
		}
		err = prepareAutomaticUpdate(u.ctx, path, asset.URL)
		u.mu.Lock()
		// 交接成功後維持忙碌，直到 APP 退出，避免顯示可重複啟動的重試按鈕。
		u.state.Opening = err == nil
		if err != nil {
			slog.Warn("自動更新準備失敗", "error", err)
			u.state.OpenError = "無法自動安裝：" + err.Error()
		}
		u.saveLocked()
		u.mu.Unlock()
		if err == nil && onOpened != nil {
			onOpened()
		}
	}()
	return nil
}

// 重新開啟前確認持久化路徑仍指向完整、符合目前 Release 的套件。
func verifyDownloadedRelease(path string, asset releaseAsset) error {
	invalid := fmt.Errorf("下載檔案遺失或驗證失敗，請重新下載。")
	home, err := os.UserHomeDir()
	if err != nil || path != filepath.Join(home, "Downloads", "YourDesk", asset.Name) {
		return invalid
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != asset.Size {
		return invalid
	}
	file, err := os.Open(path)
	if err != nil {
		return invalid
	}
	defer file.Close()
	if asset.Digest != "" {
		hash := sha256.New()
		n, err := io.Copy(hash, io.LimitReader(file, asset.Size+1))
		if err != nil || n != asset.Size || !strings.EqualFold(asset.Digest, "sha256:"+hex.EncodeToString(hash.Sum(nil))) {
			return invalid
		}
	}
	return nil
}

// 僅更新記憶體中的實際下載量，避免每一片資料都寫入設定檔。
type downloadProgress struct {
	bytes  int64
	last   time.Time
	report func(int64)
}

func (p *downloadProgress) Write(data []byte) (int, error) {
	p.bytes += int64(len(data))
	if p.report != nil && time.Since(p.last) >= 100*time.Millisecond {
		p.report(p.bytes)
		p.last = time.Now()
	}
	return len(data), nil
}

func downloadRelease(ctx context.Context, asset releaseAsset, progress func(int64)) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("無法建立下載檔案。")
	}
	dir := filepath.Join(home, "Downloads", "YourDesk")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", fmt.Errorf("無法建立下載檔案。")
	}
	file, err := os.CreateTemp(dir, ".download-*")
	if err != nil {
		return "", fmt.Errorf("無法建立下載檔案。")
	}
	defer os.Remove(file.Name())
	defer file.Close()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", asset.URL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "YourDesk")
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		host := req.URL.Hostname()
		trusted := host == "github.com" || strings.HasSuffix(host, ".githubusercontent.com")
		if len(via) >= 10 || req.URL.Scheme != "https" || !trusted {
			return fmt.Errorf("無效的下載轉址。")
		}
		return nil
	}}
	response, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("下載失敗，請稍後重試。")
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return "", fmt.Errorf("下載失敗，請稍後重試。")
	}
	hash := sha256.New()
	counter := &downloadProgress{report: progress}
	size, err := io.Copy(io.MultiWriter(file, hash, counter), io.LimitReader(response.Body, asset.Size+1))
	if progress != nil {
		progress(counter.bytes)
	}
	if err != nil || size != asset.Size {
		return "", fmt.Errorf("下載檔案不完整，請重試。")
	}
	if asset.Digest != "" && (!strings.HasPrefix(asset.Digest, "sha256:") || !strings.EqualFold(strings.TrimPrefix(asset.Digest, "sha256:"), hex.EncodeToString(hash.Sum(nil)))) {
		return "", fmt.Errorf("下載檔案驗證失敗，請重試。")
	}
	if err = file.Sync(); err != nil {
		return "", fmt.Errorf("無法儲存下載檔案。")
	}
	if err = file.Close(); err != nil {
		return "", fmt.Errorf("無法儲存下載檔案。")
	}
	path := filepath.Join(dir, asset.Name)
	if err = os.Rename(file.Name(), path); err != nil {
		return "", fmt.Errorf("無法儲存下載檔案。")
	}
	return path, nil
}
func (s *server) handleUpdates(w http.ResponseWriter, r *http.Request) bool {
	if s.updater == nil {
		return false
	}
	if s.handleLocalUpdates(w, r) {
		return true
	}
	switch {
	case r.URL.Path == "/api/updates" && r.Method == "GET":
		force := r.URL.Query().Get("force") == "true"
		prerelease := r.URL.Query().Get("prerelease") == "true"
		if prerelease && !force {
			respond(w, 400, map[string]string{"error": "請先開啟強制更新。"})
			return true
		}
		respond(w, 200, s.updater.checkChannel(r.Context(), true, force, prerelease))
	case r.URL.Path == "/api/updates/state" && r.Method == "GET":
		respond(w, 200, s.updater.snapshot())
	case r.URL.Path == "/api/updates/ack" && r.Method == "POST":
		var request struct {
			Version string `json:"version"`
		}
		if err := decode(w, r, &request); err != nil {
			fail(w, err)
			return true
		}
		s.updater.mu.Lock()
		if request.Version == s.updater.state.Version {
			s.updater.state.NotifiedVersion = request.Version
		}
		s.updater.saveLocked()
		s.updater.mu.Unlock()
		respond(w, 200, map[string]bool{"ok": true})
	case r.URL.Path == "/api/updates/notes/ack" && r.Method == "POST":
		s.updater.mu.Lock()
		s.updater.state.Notes = nil
		s.updater.state.NotesVersion = ""
		s.updater.state.ShowNotes = false
		s.updater.state.NotesTest = false
		s.updater.saveLocked()
		s.updater.mu.Unlock()
		respond(w, 200, map[string]bool{"ok": true})
	case r.URL.Path == "/api/updates/install-now" && r.Method == "POST":
		s.updater.mu.Lock()
		if s.updater.decision != nil {
			select {
			case s.updater.decision <- true:
			default:
			}
		}
		s.updater.mu.Unlock()
		respond(w, 200, s.updater.snapshot())
	case r.URL.Path == "/api/updates/cancel" && r.Method == "POST":
		s.updater.mu.Lock()
		if s.updater.decision != nil {
			// 取消取代尚未處理的立即更新要求。
			select {
			case <-s.updater.decision:
			default:
			}
			s.updater.decision <- false
		}
		s.updater.mu.Unlock()
		respond(w, 200, map[string]bool{"ok": true})
	case r.URL.Path == "/api/updates/quit" && r.Method == "POST":
		if s.closeApplication == nil {
			fail(w, fmt.Errorf("無法結束本程式"))
			return true
		}
		respond(w, 200, map[string]bool{"ok": true})
		s.closeApplication()
	case r.URL.Path == "/api/updates/download" && r.Method == "POST":
		if err := s.updater.startDownload(func() {
			if s.closeApplication != nil {
				s.closeApplication()
			}
		}); err != nil {
			fail(w, err)
		} else {
			respond(w, 200, s.updater.snapshot())
		}
	default:
		return false
	}
	return true
}
