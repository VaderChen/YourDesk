# 跨平台建置與打包

早期跨平台修正隨 [1.26.0914 build 1049](RELEASE-1.26.0914-build-1049.md) 發行；下方亦保留歷史測試條件，不能將開發分支變更視為已發布套件。

2026-09-21 原始碼同步包含[桌面深度檢查修復](DEEP-REVIEW-FIXES-2026-09-20.md)、[記憶體最佳化](MEMORY-OPTIMIZATION-2026-09-19.md)及 [Android 修正](ANDROID-REVIEW-FIXES-2026-09-20.md)。後續 Android 已於 2026-10-01 完成核心重建、正式 APK 簽章與 Android 11 真機驗證；目前版本及剩餘限制見 [Android 發行說明](ANDROID-RELEASE-2026-10-01.md)。

AV1 更新：已補上 Windows／macOS 軟體編碼、macOS VideoToolbox 硬解與軟解備援；編解碼分析頁面隱藏 128×128，但保留內部快速探測。最新支援範圍、建置與驗證限制見 [AV1 編解碼](AV1.md)。

「更新三件套」代表更新文件、上傳 GitHub、發布 Release；完整步驟見 [發布流程](RELEASE-WORKFLOW.md)。

buildMac.command／buildWin.command／buildLinux.command 與 pack.command 統一版本格式為 `1.YY.MMDD build HHmm`（台北時間）。

對外架構名稱統一使用 `x64`（包含 Intel／AMD 64 位元平台），`arm64` 維持原名。建置目標接受 `x64` 與舊 `amd64` 名稱，發布目錄、檔名及 release.json 一律使用 `x64`；Go 的 `GOARCH=amd64` 與既有 `YOURDESK_*_AMD64` 工具鏈設定保留。更新程式優先辨識新 `x64` 套件，也相容舊 `amd64` 套件。舊版 APP 若尚未包含這項辨識修正，需手動下載新命名的安裝包。

## 使用方式

```sh
./buildMac.command       # 僅 Mac arm64，含簽章及公證
# 或
./buildWin.command       # Windows x64、WOA ARM64 與 WinPE x64 實驗版
./buildLinux.command     # Linux x64、arm64 命令列 Host（另擇一次建置）
./pack.command --no-build
# 或一次建置與打包
./pack.command
```

需要 Go 1.27.1 以上、Python 3.9 以上、zsh。macOS 桌面版使用 Xcode Command Line Tools。從 macOS 建置 Windows x64 桌面版需要 MinGW 的 gcc、g++、windres；Windows 預設封裝為 Portable ZIP，不需要 NSIS。公開 Release 固定設定 `YOURDESK_WINDOWS_INSTALLER=0`。舊流程相容用途若需額外產生 NSIS，可明確設定 `YOURDESK_WINDOWS_INSTALLER=1` 並提供 makensis；產物不列入公開附件。

macOS 本機 `runUITest.command` 也會建置 FFmpeg／libaom 與 TurboJPEG；首次建置前須安裝 CMake 與 pkg-config：

```sh
brew install cmake pkgconf
```

Homebrew 的 `pkgconf` 提供 `pkg-config` 指令。x64 原生影音建置另外需要 `nasm`；`make` 與 C/C++ 編譯器由 Xcode Command Line Tools 提供。缺少工具時會在下載來源前停止並列出原因，不會自動安裝全域套件。

原生影音產物保留在專案內的 `.local-run/software-video` 與 `.local-run/turbojpeg`。建置指令使用相對目錄，依賴 FFmpeg／CMake 的標準流程，不預先建立來源別名或覆寫 pkg-config prefix；專案應置於不含空白的本機路徑。
FFmpeg 組態以相對來源／安裝目錄及 `PATH` 工具名稱記錄建置參數；C／C++ 來源與除錯資訊透過 prefix-map 映射為相對路徑，Go／CGo 使用 `-trimpath`。原生函式庫在驗證及打包複製前都會檢查路徑；建置旗標改變使用獨立快取，保留先前產物。
TurboJPEG 的 x64 NASM 組語建置使用 `--reproducible`，避免 COFF 來源檔名欄位留下本機路徑；請使用 NASM 2.16 或更新版本。此旗標納入快取識別，舊快取不會覆寫或略過路徑驗證。
libaom 的 `aom.pc` 使用標準 `${pcfiledir}` 變數定位相鄰安裝目錄，避免記錄搬移前的路徑，也避免 FFmpeg 的 C locale 將中文路徑轉義後找不到標頭。
FFmpeg 的 `install/`（二進位、連結庫及標頭）與 `metadata/`（組態、授權與內容指紋）會長期保留。來源版本／內容、FFmpeg 編譯腳本、編譯器路徑／檔案、建置旗標改變，或產物遺失／內容損壞時才重建；一般 YourDesk 程式或產物清理邏輯修改不重編 FFmpeg。舊版已完成產物會直接接管，不因新增此機制重編。
每次 FFmpeg 建置或重用成功後，只清除該平台的 `aom/`、`ffmpeg/` 工作目錄（物件檔、CMake／Make 快取）；失敗時保留診斷資料。固定雜湊的來源封存、已解壓來源與授權資料保留，用於離線重建、偵測來源修改及隨包提供來源，不清理 Go 全域快取或其他專案。不要整個刪除 `.local-run/software-video`；那會連已保存的二進位一起刪除。
Go／CGo 會切換到不同套件目錄，標頭／函式庫搜尋路徑於執行時由專案位置推導，並對整個 `-I`／`-L` 參數加引號；沒有寫死磁碟名稱或使用者路徑。

macOS 僅支援 Apple Silicon（arm64），不支援 Intel（x64）；手動指定 darwin/x64 也會拒絕建置與封裝。

macOS 主程式、FFmpeg／libaom、TurboJPEG 統一最低版本為 13.0；專案指定的 [Go 1.27 已不支援 macOS 12](https://go.dev/doc/go1.27#darwin)，僅降低 C 編譯旗標無法恢復舊系統支援。`scripts/macos_build.py` 設定 CGo、CMake 與 FFmpeg 的 deployment target，並直接核對 Mach-O load commands。高於最低支援版本或非 arm64 macOS 的產物會阻止本機建置／正式封裝，不能只靠 Info.plist 宣告相容。Siri extension 同樣為 13.0，較新的系統功能仍須執行期可用性檢查。變更最低版本會產生新的原生建置快取，不覆蓋舊版二進位；新快取完成後照常重用。

pack.command 預設目標：

| 目標 | 內容 | 封裝 |
| --- | --- | --- |
| macOS arm64 | 原生 Client UI、遠端顯示 | YourDesk.app、DMG |
| Windows x64 | 原生 Client UI、遠端顯示 | Portable ZIP + 服務更新 ZIP |
| Windows arm64（WOA） | 原生 ARM64 Client UI、遠端顯示 | ARM64 Portable ZIP + 服務更新 ZIP |
| WinPE x64（實驗性） | 原生 Win32 救援 Host | 便攜 ZIP |

Linux 提供 x64／arm64 命令列 Host ZIP；圖形處理與 REMOTE 尚未提供。Windows arm64（WOA）列入預設目標，需要 LLVM-MinGW 的 aarch64 編譯器及 windres。

一般桌面版的原生 Client／遠端顯示 強制使用 CGO；缺少工具鏈會明確停止，不產生無法開啟介面的替代執行檔。

```sh
YOURDESK_BUILD_TARGETS=darwin/arm64,windows/x64,windows/arm64 ./pack.command
YOURDESK_VERSION='1.26.0908 build 1800' ./pack.command
# 已建置版本重新封裝
YOURDESK_VERSION='1.26.0908 build 1800' ./pack.command --no-build
```

其他環境變數：

- `YOURDESK_CC_WINDOWS_ARM64`、`YOURDESK_CXX_WINDOWS_ARM64`：各目標的編譯器；後綴同樣支援 DARWIN_ARM64 等組合。
- `YOURDESK_CGO_CFLAGS_<目標>`、`YOURDESK_CGO_CXXFLAGS_<目標>`、`YOURDESK_CGO_LDFLAGS_<目標>`：目標專用編譯旗標。
- `YOURDESK_WINDOWS_ICON_PATH`：Windows ICO 圖示；預設為 assets/branding/yourdesk.ico，建置時嵌入每個 EXE。
- `YOURDESK_WINDRES_AMD64`、`YOURDESK_WINDRES_ARM64`：對應平台的資源編譯器。
- `YOURDESK_MAC_ICON_PATH`：自訂 icns；未指定時從專案圖像轉換。
- `YOURDESK_CODESIGN_IDENTITY`：macOS Developer ID Application 簽章身分。
- `YOURDESK_NOTARY_PROFILE`：必填，指定已儲存在本機 Keychain 的 notarytool profile；專案不保存個人設定名稱或認證資料。

未指定簽章身分時優先選擇 Keychain 的 Developer ID Application；找不到時停止建置，不退回 ad-hoc。固定 Developer ID 可讓 macOS 依簽章身分辨識更新版本；buildMac.command 的 App 與 pack.command 的 DMG 均必須完成 Apple 公證、附加並驗證票根與 Gatekeeper 評估；任一步驟失敗即停止。Windows ZIP 內的執行檔目前未做 Authenticode 簽章；公開發行不提供 NSIS 安裝包。

## macOS 公證憑證設定

若出現 `No Keychain password item found for profile`，表示目前使用者的 Keychain 找不到指定名稱的公證設定；Developer ID 簽章憑證與公證登入設定是兩件事。建置會在編譯及清理 `dist` 前停止。

在本機終端機建立設定（將 `PROFILE_NAME` 換成錯誤訊息中的名稱）：

```sh
xcrun notarytool store-credentials 'PROFILE_NAME'
```

依互動提示輸入 Apple ID、Team ID 與 app 專用密碼；app 專用密碼可在 [Apple 帳號管理](https://account.apple.com/) 建立。認證資料只存入本機 Keychain，不要寫入專案或聊天內容。若已有其他名稱的設定，可直接使用該名稱：

```sh
YOURDESK_NOTARY_PROFILE='PROFILE_NAME' ./buildMac.command
```

公證憑證不存在、Apple 驗證失敗或網路異常時，均維持停止建置，不跳過公證。

## 輸出與啟動

`dist/` 直接保存 `macos-arm64/`、`windows-x64/`、`windows-arm64/`、`winpe-x64/` 平台目錄，以及 release.json 與 SHA256SUMS，不再建立版本號子目錄。版本仍記錄於 release.json、應用程式及安裝包檔名。buildMac.command／buildWin.command／buildLinux.command 與預設 pack.command 會先清空專案的 dist，再於暫存目錄建置，成功後才發布產物。pack.command --no-build 依 dist/release.json 封裝現有產物，不清空 dist；若另指定 YOURDESK_VERSION，必須與現有版本一致。舊版版本子目錄需重新建置一次。清理會拒絕符號連結或非預期的 dist 路徑。對應本機平台的執行檔同步放入 bin。

每次 Release 前須在本機準備專案根目錄的 `release_zh-Hant.note`、`release_en.note`、`release_ja.note`、`release_ko.note`。這些檔案不提交到 GitHub 原始碼；`pack` 會驗證每檔 1 至 3 行面向使用者的簡短更新重點，並將它們作為 Release 附加資產。新版首次啟動時顯示對應語言的重點，確認後清除使用者更新狀態中的暫存內容；不刪除 App／安裝目錄內的更新重點，以維持 macOS 資源簽章有效。macOS 封裝加入更新重點後，須重新簽署外層 App 並驗證、公證。

macOS 開啟 YourDesk.app；Windows 開啟 YourDesk.exe（需 WebView2 Runtime）。入口會啟動同目錄的 yourdesk-client，Client 再管理 遠端顯示；關閉視窗仍常駐 Tray，從 Tray 選單結束程式。

Windows 套件包含繁體中文、英文、日文、韓文的 README.txt，使用 YourDesk.exe 啟動。

本專案僅提供 Client／遠端顯示，不含中央 Server 原始碼或執行檔。封裝使用明確檔案清單，不包含本機設定、連線密碼或 TLS 私鑰。Client 的 IP 直連 TLS 身分於本機首次使用時產生。雜湊清單只用於檔案完整性核對，不代表簽章或公證。

外接磁碟上的 AppleDouble `._*` 與 `.DS_Store` 不屬於執行時內容。FFmpeg 複製 Windows DLL 與授權文件、建置完成後搬移平台目錄時，都會排除這些中繼檔；真正的 DLL 仍須通過數量、相依性與原生路徑檢查。

macOS 遠端顯示 使用內嵌 WebView 標題列。全螢幕以無邊框視窗模擬，保留同一個視窗與繪圖表面；雙擊標題區或使用縮放選單切換。工具列預設隱藏，頂端停留一秒浮現。原始鍵盤模式下 Ctrl／Cmd + Shift + F 與 F12 傳至遠端，不作為本機快捷鍵。完整操作與平台差異見[使用說明](../README.md)。

本機 runUITest.command、localRun.command、remoteRun.command、remoteClientOnly.command 皆在編譯後呼叫 scripts/sign-local.sh，使用相同 Developer ID 並驗證簽章後才執行。buildMac.command 產生的 macOS 原始執行檔與 App 也使用同一身分；直接手動 go build 不會自動執行簽章，執行前應呼叫此腳本。

Apple 平台目錄僅輸出 YourDesk.app（build）與 DMG（pack）；獨立執行檔與雜湊清單不放入 Apple 平台目錄，README.txt 隨附於平台目錄與 DMG。共用 release.json 與 SHA256SUMS 保留在 dist 根目錄；本機 bin 由 App 內的執行檔同步。

路徑以腳本所在的專案目錄為基準，移動專案後仍可建置。編譯使用 `-trimpath` 並移除除錯符號；公證設定由環境變數提供。DMG 的 `/Applications` 是 macOS 安裝捷徑，並非開發者本機目錄。

## 更新套件命名

自動更新讀取 `VaderChen/YourDesk` 最新正式 Release，不使用草稿或預發行版本。版本比較沿用 `1.YY.MMDD-build-HHmm` 或 `1.YY.MMDD build HHmm`；正式建置須注入正確版本。

「關於」的強制更新開關可讓手動檢查忽略版本比較，下載最新正式 Release。下載驗證完成後以紅字倒數 10 秒，使用者可取消或立即更新；到期後交給獨立更新程序，結束 APP、安裝並重新啟動。此流程會中斷遠端連線。

開啟「強制更新」後，「檢查更新」左側會顯示「安裝測試版本」。按下後查詢 GitHub 已公開的 Prerelease，依發布時間選取最新測試版，顯示版本與更新重點供確認；允許安裝相同或較舊版本。確認後沿用目前平台的套件選擇、下載驗證及安裝流程。沒有測試版或對應平台套件時不會改裝正式版。背景檢查不會自動選取測試版，手動「檢查更新」可切回正式版。

下載依目前系統與執行檔架構選擇資產，命名與 `scripts/release.py` 一致：

- `YourDesk-<版本>-macos-arm64.dmg`
- `YourDesk-<版本>-windows-x64-portable.zip`
- `YourDesk-<版本>-windows-arm64-portable.zip`
- `YourDesk-<版本>-windows-x64-service.zip`（登入前服務更新專用）
- `YourDesk-<版本>-windows-arm64-service.zip`（登入前服務更新專用）

Windows 兩種架構都必須同時上傳 Portable 與服務 ZIP。APP 優先下載 Portable ZIP 並沿用既有倒數、取消、套用與還原流程；服務自行取得同版同架構的服務 ZIP。發布時指定 `YOURDESK_WINDOWS_INSTALLER=0`，不產生或上傳 `-setup.exe`；舊安裝格式的相容程式碼不代表仍提供安裝包。

請將安裝包作為 Release 資產提供；原始碼壓縮包不作為安裝包。缺少符合架構的資產時，程式顯示原因並停用提醒視窗的下載按鈕。下載驗證資產大小及 API 提供的 SHA-256；簽章、公證與下載完整性驗證是不同步驟。

## 設定與驗證範圍

執行階段設定寫入作業系統使用者設定目錄的 `YourDesk/`，不寫入 App／EXE 目錄。主畫面、站台、遠端顯示 與更新狀態分開保存；打包時不得納入這些本機資料。

原始碼的編譯與 JavaScript／JSON 語法檢查不會自動完成套件簽章、公證或實機操作驗證。建置產物是否已封裝，請以實際執行的建置／打包流程為準。

兩個 build 入口固定各自平台，不受 YOURDESK_BUILD_TARGETS 覆寫。每次 build 都會清空 dist，先後執行兩者不會合併產物；需要同時建置並打包兩平台時直接執行 pack.command。Windows 建置入口預設包含 x64、ARM64 與 WinPE x64 實驗版；若只需要 ARM64，可使用 YOURDESK_BUILD_TARGETS=windows/arm64 搭配 pack.command，或直接呼叫 scripts/release.py build。

這三個 .command 入口為本機檔案，依 .gitignore 不上傳 GitHub。其他 checkout 可直接使用 `YOURDESK_BUILD_TARGETS=darwin/arm64 python3 scripts/release.py build` 或 `YOURDESK_BUILD_TARGETS=windows/x64,windows/arm64,winpe/x64 python3 scripts/release.py build`，打包使用 `python3 scripts/release.py pack`。

Windows 執行時透過 internal/childprocess 統一建立子程序，使用 CREATE_NO_WINDOW 禁止 PowerShell 等背景工具建立主控台；不設定 HideWindow，保留 Client／遠端顯示 的 GUI 顯示。裝置識別已改用 MachineGuid，必要時查詢 SMBIOS UUID，不再使用 CPU ID；詳見 [Windows 裝置 ID](WINDOWS-DEVICE-ID.md)。

## WinPE 實驗性便攜包

WinPE 不使用 Installer，固定封裝為 `dist/winpe-x64/YourDesk-<版本>-winpe-x64-experimental.zip`；內含救援 EXE、`start-yourdesk.cmd`、說明與授權文件。解壓後執行 CMD 初始化網路並開啟 Host。尚未完成 WinPE 實機驗證。

預設打包與 Windows 建置入口均包含此目標；只需 WinPE 時使用 `YOURDESK_BUILD_TARGETS=winpe/x64 python3 scripts/release.py pack`，此入口仍會清空 `dist`。WinPE 使用 Go 純交叉編譯，不需要 MinGW、NSIS 或 WebView2。

獨立入口 `./scripts/build-winpe.sh` 共用相同建置與 ZIP 邏輯，僅更新 `.local-run/winpe-dist/YourDesk-WinPE-x64-experimental.zip`，不清理 `dist`。功能及限制見 [WinPE 實作](WINPE-IMPLEMENTATION.md)。

## WOA 工具鏈

使用官方 LLVM-MinGW macOS universal 套件，解壓後可將 bin 加入 PATH，或設定 YOURDESK_LLVM_MINGW 為工具鏈根目錄。亦會搜尋 ~/.local/share/yourdesk/toolchains/llvm-mingw。工具鏈不隨原始碼提供；新電腦或新的使用者帳號須另外安裝，不能以純 Go 模組的交叉編譯成功判定桌面版工具已齊備。

已驗證的工具鏈為 `20260908 UCRT`，官方 macOS universal 封存的 SHA-256 為 `d1dc5d1ecf3a3ced5ed5544c72f1acd0c8e84eb3024d520ecc6b143eec62a149`。安裝步驟：

1. 使用 Homebrew 安裝 `cmake nasm pkgconf`；NASM 用於 x64 SIMD。選擇產生 NSIS 安裝包時再安裝 `nsis`。
2. 從下方官方發行頁下載 `llvm-mingw-20260908-ucrt-macos-universal.tar.xz`，使用 `shasum -a 256` 核對上述雜湊。
3. 將封存內的工具鏈目錄放到 `~/.local/share/yourdesk/toolchains/llvm-mingw`，確認該目錄下直接包含 `bin/`。安裝至此預設位置後，雙擊 `buildWin.command` 不需另外設定環境變數。
4. 執行 `./buildWin.command`，完成後使用 `python3 scripts/release.py pack --no-build` 產生 Portable／服務 ZIP。首次建置會下載並編譯 TurboJPEG、FFmpeg 及 libaom，後續使用本機快取。

WOA 採原生 ARM64 編譯，不以 x64 模擬版替代；圖示資源也使用 ARM64 windres。建置產物為 dist/windows-arm64/，免安裝包檔名使用 windows-arm64-portable.zip，其中 YourDesk 三個 EXE 為原生 ARM64；仍須 WOA 實機確認硬體加速與周邊輸入相容性。

工具鏈來源：[LLVM-MinGW 官方發行頁](https://github.com/mstorsjo/llvm-mingw/releases)。ARM64 發布需核對三個原生 EXE、DLL 相依閉包及 Portable／服務 ZIP；交叉編譯與靜態核對不等同 WOA 實機功能測試。

## 畫面增強模型

macOS 建置會透過 go:embed 同時嵌入 QuickSRNet Small 與 SESR M5 Core ML 套件，不需另外下載模型。Windows 仍提供 FSR 1；Core ML 列為不支援。模型轉換與授權見 [QUICKSRNET.md](QUICKSRNET.md)。GitHub Release 說明提供繁中、英文、日文與韓文，專案技術文件維持繁體中文。

## 無終端機的本機 UI 試跑

雙擊專案根目錄的 `clientUI.app`，會在背景呼叫 `runUITest.command` 完成建置、簽章及啟動，不開啟 Terminal。輸出寫入 `.local-run/client-ui.log`，失敗時顯示提示。可用 `scripts/create-client-ui-launcher.sh` 重建此本機 App。直接雙擊 `runUITest.command` 仍依 macOS 行為開啟終端機，適合查看即時記錄。

## 補幀模型與本機啟動

RIFE 4.25 Lite 的轉換模型內嵌於 `internal/frameinterp`，來源、SHA256 與 MIT 授權一併保存。重建模型使用 `scripts/convert-rife.py` 與 `scripts/rife_model` 原始權重；一般 Go 建置不需要 Python 轉換環境。發行套件另附第三方模型授權。

`runUITest.command` 取代 `clientUI.command`；需要不顯示 Terminal 的本機入口時，以 `scripts/create-client-ui-launcher.sh` 產生 `clientUI.app`。本機記錄位於 `.local-run/client-ui.log`。

### 本機更新流程測試

從 `clientUI.app` 啟動時，會啟用 `YOURDESK_TEST_UPDATE=1`：只有手動按下「檢查更新」時放行版本比較。按「下載並自動更新」後，會下載正式套件、結束 APP、安裝並啟動正式版；這是真正的安裝，不是模擬。開發啟動器本身不被覆蓋。測試狀態不改寫正式更新紀錄。

若程式仍在執行，請先完整結束後再開啟 `clientUI.app`。一般安裝版與直接執行 `runUITest.command` 維持正常版本判斷；後者也可用 `YOURDESK_TEST_UPDATE=1 ./runUITest.command` 啟用相同測試。

Linux CLI 目標為 `linux/x64`、`linux/arm64`，兩者均包含於預設全平台建置，輸出 `YourDesk-版本-linux-架構-cli.zip`。套件只有 Host，不包含圖形 顯示區域。各平台 README 提供繁中、英、日、韓使用方式；不附重複的使用說明.txt。

## Windows／macOS FFmpeg LGPL

Windows 桌面 Client／顯示區域 正式建置使用 `turbojpeg,ffmpeg` tags，附帶三個 FFmpeg 動態庫、授權與來源封存。快取以來源版本、編譯器與組態識別；命中有效快取便不重新編譯。DLL 相依閉包檢查會阻止缺檔套件發布。macOS 的 AV1 透過 FFmpeg 接入 VideoToolbox 硬解與 libaom 軟體編解碼，隨附三個 dylib；H.264／HEVC 保留原生 VideoToolbox。詳見 [編解碼分析](HARDWARE-DETECTION.md)。

桌面 Release 打包不包含 `android/`、`androidcore/` 與本機編譯輸出；預設六個平台維持不變。這是封裝範圍，不代表 Android 原始碼未納入 Git。

## Android Viewer

Android 使用獨立的 `android/core` Go module，不會自動取得桌面 core 的變更；Java APP 依賴 `android/libs/androidcore.aar`。目前加入的 Go API 必須先重建 AAR 才能進入 APK，不能只執行 `assembleRelease` 沿用舊核心。

以 `python3 scripts/android_release.py build` 產生正式簽章 APK 並封裝為發行 ZIP，版本由 `android/version.properties` 管理。流程驗證或重建 Go AAR／CameraX JNI，執行 Release lint，並檢查 APK 的版本、非 Debug 狀態、16 KB ELF／ZIP 對齊及 v2／v3 簽章；正式憑證須由維護者提供。ZIP 內含原版 APK、四語安裝說明、授權與校驗清單，GitHub 上傳 `.zip`、`.zip.sha256`、`.zip.json`。既有 APK 可用 `pack --apk <路徑>` 驗證後封裝。完整環境與個別回歸命令見 [Android 建置與測試](ANDROID-BUILD.md)。

build 1524 已於 Android 11 手機安裝並實際連線，確認站台與記憶密碼保留、串流後關閉按鈕位置正確。Android 16、16 KB pagesize 裝置及跨廠解碼器仍須另行驗收。Android 使用 MediaCodec／JPEG，不封裝 FFmpeg；桌面既有 FFmpeg 產物保留。

## Siri 擴充

macOS 正式 App 封裝現在需要完整 Xcode 27 SDK，用於編譯 App Intents Extension 與新版 Siri AI schema。Go 裸執行檔建置不包含 Siri 系統索引。擴充會在外層簽署與公證前完成建置、metadata 檢查及簽署，不能只複製 Go 執行檔作為 Siri 發行包。支援範圍與驗證限制見 [SIRI.md](SIRI.md)。

## 封裝體積與共用版號

macOS DMG 使用 ULMO（LZMA）壓縮，支援範圍涵蓋產品要求的 macOS 13 以上；Windows 免安裝、WinPE 與 Linux ZIP 使用標準 Deflate 第 9 級。僅舊流程相容用途的 NSIS 保留既有 solid LZMA，公開 Release 不含此格式。壓縮在封裝階段執行，可能增加建包時間；不改變解壓後的功能或資料。

共用版號位於 `internal/buildinfo`，正式建置以 `-X 'yourdesk/internal/buildinfo.Version=1.YY.MMDD build HHmm'` 注入；顯示區域 不再為了讀取版號而依賴整個 `clientui`。自行建置的腳本應同步使用此符號。未注入版號時，仍採執行檔修改時間產生開發版號。

2026-09-14 本機比較：build 1007 的相同 DMG 內容由 65,554,123 bytes 壓縮到 53,115,461 bytes（62.5 → 50.7 MiB，減少 18.97%）；掛載後 App 的 35 個檔案／連結完全一致。同一份工作樹與建置旗標下，拆除版號依賴使 顯示區域 由 48,201,522 降到 47,013,186 bytes，另減少約 1.1 MiB；此減少量尚未包含於前述 DMG 比較數字。

本輪保留編解碼、AI 模型、第三方授權、精確來源封存與重建腳本；未刪除功能。已完成映像校驗與內容比對、版號注入一致性，以及 FFmpeg／TurboJPEG 顯示區域 和管理介面 Smoke。體積比較映像只用於驗證，尚未重新簽章、公證或發布正式套件。

### 第三方授權

建置時由 `scripts/go_licenses.py` 依各平台實際編入的 Go 模組產生 `ThirdPartyLicenses/Go-modules-LICENSES.txt`；模組缺少授權檔時停止建置。Android 的同名檔案位於 `android/app/src/main/assets/third_party/go-modules`，由 `android_release.py build` 更新並納入版本控制；更新相依套件後若未重新產生，`scripts/test_go_licenses.py` 會失敗。

桌面版與 Android 使用修改過的 `pion/sctp` 與 `pion/dtls`，放在 `android/core/third_party`，由兩個 `go.mod` 的 `replace` 指定；授權清單標示為 `(modified)`。升級時以新版原始碼取代（不含 `_test.go`、`testdata`、`examples` 與 `e2e`），保留 `yourdesk.go` 與 `yourdesk_test.go`，再重新套用標示 `YourDesk` 的部分：

- `sctp`：`association.go`、`packet.go` 與 `ack_timer.go`。原因見[重送也遺失的封包](PACKET-LOSS-2026-12-25.md#由傳輸層補上重送也遺失的封包2026-12-30)與[減少 CPU](CPU-USAGE-2026-12-29.md#傳輸層的封包數與複製2026-12-30)。
- `dtls`：`conn.go`。原因見[加密層的 goroutine](CPU-USAGE-2026-12-29.md#加密層的-goroutine2026-12-30)。

桌面版的檢視端另使用修改過的 Ebitengine v2.9.11（`github.com/hajimehoshi/ebiten/v2`，Apache 2.0 授權），放在 `third_party/ebiten`，修改只影響 macOS。升級時：

1. 以新版原始碼取代，只保留檢視端用到的套件目錄（`go list -deps ./cmd/remote` 列出的，加上 `internal/graphicsdriver/playstation5`，少了它 `go mod tidy` 會失敗），不含 `_test.go`。
2. 保留檔名以 `yourdesk` 開頭的檔案，再重新套用 `internal/graphics` 的 `bytes.go`、`math.go`，`internal/graphicscommand/command.go`，`internal/graphicsdriver/graphics.go`，`internal/graphicsdriver/metal` 的 `graphics_darwin.go`、`displaylink_macos.go`、`view_darwin.go`、`view_ios.go`、`ca/ca_darwin.go`、`mtl/mtl_darwin.go`，以及 `internal/ui` 的 `context.go`、`input_glfw.go`、`ui_glfw.go`、`window_glfw.go` 中標示 `YourDesk` 的部分（`context.go` 另移除了 `maxSkipCount`，改由 `yourdesk_*.go` 定義）。原因見[引擎的貼圖與上傳](VIEWER-REDRAW-2026-12-25.md#引擎的貼圖與上傳2026-12-31)、[靜止時等待系統事件](VIEWER-REDRAW-2026-12-25.md#靜止時等待系統事件2026-12-31)、[播放時的 CPU](VIEWER-REDRAW-2026-12-25.md#播放時的-cpu2026-12-31)、[直接顯示解碼結果](VIEWER-REDRAW-2026-12-25.md#直接顯示解碼結果2026-12-31)與[螢幕更新的通知](VIEWER-REDRAW-2026-12-25.md#螢幕更新的通知2027-01-01)。
3. 在專案根目錄執行 `go test -race github.com/hajimehoshi/ebiten/v2/internal/graphics github.com/hajimehoshi/ebiten/v2/internal/graphicsdriver/metal github.com/hajimehoshi/ebiten/v2/internal/ui`（不開啟視窗，需要有 Metal 的 Mac），並加上 `MTL_DEBUG_LAYER=1 MTL_SHADER_VALIDATION=1` 再執行一次；以及 `YOURDESK_WINDOW_SMOKE=1` 的 `./cmd/remote` 測試（會開啟視窗）。

**`replace` 指向專案內的目錄時，`go get -u` 不會更新這三個函式庫，弱點掃描也可能略過。** 上游發布安全更新時須手動合併，尤其是負責加密的 `pion/dtls`；目前為 v3.1.8。

### Windows Portable 發行政策

目前 Windows x64／ARM64 公開下載均使用 `-portable.zip`。首次安裝請完整解壓後執行 `YourDesk.exe`。新版 APP 偵測更新後會下載、驗證 GitHub 雜湊與套件清單／架構，退出後備份、解壓替換並重新啟動；失敗時嘗試還原，保留使用者額外檔案。已啟用的登入前服務沿用服務更新交接。舊 APP／舊服務尚不支援 Portable 協定時，第一次升級需手動處理。ZIP 內的 Windows EXE 仍未簽章。

若確定需要 NSIS，可用 `YOURDESK_WINDOWS_INSTALLER=1 ./pack.command --no-build` 額外產生安裝包；一般 Release 不上傳該附件。
