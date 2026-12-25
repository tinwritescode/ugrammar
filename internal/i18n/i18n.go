// Package i18n holds the words the Go side shows the user: popover messages, notifications, menus and
// dialogs. The web UI has its own table in src/renderer/i18n.ts.
package i18n

import "strings"

// Lang is the UI language the user picked on first launch; "" until then.
type Lang string

const (
	EN Lang = "en"
	VI Lang = "vi"
)

var Langs = []Lang{EN, VI}

// ExplainLang is the value for the explainLang setting, so per-fix reasons start in the same language.
func (l Lang) ExplainLang() string {
	if l == VI {
		return "Vietnamese"
	}
	return "English"
}

// Strings has one field per message; {name} marks a value filled in with Fill.
type Strings struct {
	Checking     string
	SkipExcluded string
	SkipSecure   string
	SelectFirst  string
	// {code}
	ReadFailed   string
	FocusChanged string
	// {code}
	WriteFailed string
	// Appended to the write error once the fix was copied.
	FixOnClipboard string
	GrantAX        string
	NeedsAX        string
	TooShort       string
	// {msg}
	CheckFailed string
	EngineError string
	// A trailing ✓ marks a success message for the popover.
	NoErrors string
	Applied  string
	// {hotkey}
	AutoWriteFailed string
	// {error}
	HotkeyFailed string
	// {version}
	UpdateInstalled string
	Ready           string
	CheckingStatus  string
	Paused          string
	Error           string
	NeedsPermission string
	// {status}
	MenuStatus string
	// {hotkey}
	MenuFix      string
	MenuPause    string
	MenuSettings string
	MenuQuit     string
	RewriteAs    string
	HowItReads   string
	Natural      string
	Formal       string
	Friendly     string
	Short        string
	Translate    string
	WelcomeTitle string
	// {hotkey} {endpoint}
	WelcomeBody string
	GetStarted  string
	// {error}
	SettingsSaveFailed string
	// {error}
	KeySaveFailed string
	ConnectTitle  string
	// {endpoint}
	ConnectBody string
	ConnectOk   string
	Cancel      string
	// Claude engine failures the user can act on.
	ClaudeLogin string
	// {msg}
	ClaudeLimit   string
	ClaudeMissing string
	// {model}
	ClaudeModel string
	// {msg}
	ClaudeTimeout string
	// {msg}
	AutoCheckFailed string
}

var english = Strings{
	Checking:           "Checking…",
	SkipExcluded:       "Skipped: this app is on the excluded list.",
	SkipSecure:         "Skipped: password or secure field.",
	SelectFirst:        "Select some text first.",
	ReadFailed:         "Could not read the selection ({code}).",
	FocusChanged:       "Focus changed; text not replaced.",
	WriteFailed:        "Could not replace text ({code}).",
	FixOnClipboard:     "The fix is on your clipboard: paste it with ⌘V.",
	GrantAX:            "Grant Accessibility permission",
	NeedsAX:            "ugrammar needs Accessibility permission (System Settings → Privacy & Security → Accessibility).",
	TooShort:           "Too short to check (under 3 words).",
	CheckFailed:        "Check failed: {msg}. Your text was not changed.",
	EngineError:        "Engine error",
	NoErrors:           "No mistakes ✓",
	Applied:            "Fixed, ⌘Z to undo ✓",
	AutoWriteFailed:    "Could not fix it. Select the sentence and press {hotkey}",
	HotkeyFailed:       "Could not register hotkey ({error}). It may be in use by another app.",
	UpdateInstalled:    "Version {version} is installed. Restart ugrammar from the menu bar to use it.",
	Ready:              "Ready",
	CheckingStatus:     "Checking…",
	Paused:             "Paused",
	Error:              "Error",
	NeedsPermission:    "Needs Accessibility permission",
	MenuStatus:         "Status: {status}",
	MenuFix:            "Fix selection: {hotkey}",
	MenuPause:          "Pause",
	MenuSettings:       "Settings…",
	MenuQuit:           "Quit ugrammar",
	RewriteAs:          "Rewrite selection as…",
	HowItReads:         "How does it read?",
	Natural:            "Natural",
	Formal:             "Formal",
	Friendly:           "Friendly",
	Short:              "Short",
	Translate:          "Translate",
	WelcomeTitle:       "Welcome to ugrammar",
	WelcomeBody:        "1. Select text and press {hotkey} to proofread. ⌥⌘T rewrites in a tone.\n2. Click the ug icon in the menu bar for everything else: auto-check, tone, engine, dictionary.\n\nPrivacy: checked text is sent to {endpoint} (change it from the ug menu-bar panel). Password fields and excluded apps are never read. Text is never logged or stored.",
	GetStarted:         "Get started",
	SettingsSaveFailed: "Could not save settings ({error}).",
	KeySaveFailed:      "Could not save the API key ({error}). Nothing was changed.",
	ConnectTitle:       "Connect ugrammar?",
	ConnectBody:        "A link asks ugrammar to send your checked text to {endpoint} with a new license key. This replaces your current engine and API key. Only connect if you just clicked Connect on your account page.",
	ConnectOk:          "Connect",
	Cancel:             "Cancel",
	ClaudeLogin:        "Claude is not signed in on this Mac. Run `claude` in Terminal, then /login",
	ClaudeLimit:        "Your Claude plan has no usage left right now ({msg})",
	ClaudeMissing:      "Claude Code was not found. Install it, or set its path in Settings",
	ClaudeModel:        "Your Claude account cannot use the model “{model}”. Pick another in Settings (haiku, sonnet…)",
	ClaudeTimeout:      "Claude did not answer ({msg}). Check your internet connection",
	AutoCheckFailed:    "Check as you type is not working: {msg}",
}

var vietnamese = Strings{
	Checking:           "Đang kiểm tra…",
	SkipExcluded:       "Bỏ qua: app này nằm trong danh sách bỏ qua.",
	SkipSecure:         "Bỏ qua: ô mật khẩu hoặc ô bảo mật.",
	SelectFirst:        "Hãy chọn chữ trước.",
	ReadFailed:         "Không đọc được đoạn đã chọn ({code}).",
	FocusChanged:       "Đã chuyển sang ô khác, chữ chưa được thay.",
	WriteFailed:        "Không thay được chữ ({code}).",
	FixOnClipboard:     "Bản sửa đã nằm trong clipboard: dán bằng ⌘V.",
	GrantAX:            "Cần cấp quyền Accessibility",
	NeedsAX:            "ugrammar cần quyền Accessibility (Cài đặt hệ thống → Quyền riêng tư & Bảo mật → Trợ năng).",
	TooShort:           "Quá ngắn để kiểm tra (dưới 3 từ).",
	CheckFailed:        "Kiểm tra thất bại: {msg}. Chữ của bạn chưa bị đổi.",
	EngineError:        "Lỗi engine",
	NoErrors:           "Không có lỗi nào ✓",
	Applied:            "Đã sửa, ⌘Z để hoàn tác ✓",
	AutoWriteFailed:    "Không sửa được, hãy chọn câu rồi bấm {hotkey}",
	HotkeyFailed:       "Không đăng ký được phím tắt ({error}). Có thể app khác đang dùng.",
	UpdateInstalled:    "Đã cài bản {version}. Khởi động lại ugrammar từ thanh menu để dùng.",
	Ready:              "Sẵn sàng",
	CheckingStatus:     "Đang kiểm tra…",
	Paused:             "Đã tạm dừng",
	Error:              "Có lỗi",
	NeedsPermission:    "Cần quyền Accessibility",
	MenuStatus:         "Trạng thái: {status}",
	MenuFix:            "Sửa đoạn đã chọn: {hotkey}",
	MenuPause:          "Tạm dừng",
	MenuSettings:       "Cài đặt…",
	MenuQuit:           "Thoát ugrammar",
	RewriteAs:          "Viết lại đoạn đã chọn…",
	HowItReads:         "Người đọc thấy thế nào?",
	Natural:            "Tự nhiên",
	Formal:             "Trang trọng",
	Friendly:           "Thân thiện",
	Short:              "Ngắn gọn",
	Translate:          "Dịch",
	WelcomeTitle:       "Chào mừng đến với ugrammar",
	WelcomeBody:        "1. Chọn chữ rồi bấm {hotkey} để sửa. ⌥⌘T viết lại theo giọng văn.\n2. Bấm biểu tượng ug trên thanh menu cho mọi thứ khác: tự kiểm tra, giọng văn, engine, từ điển.\n\nRiêng tư: chữ cần kiểm tra được gửi tới {endpoint} (đổi trong bảng ug trên thanh menu). Ô mật khẩu và app bỏ qua không bao giờ bị đọc. Chữ không bao giờ được ghi log hay lưu lại.",
	GetStarted:         "Bắt đầu",
	SettingsSaveFailed: "Không lưu được cài đặt ({error}).",
	KeySaveFailed:      "Không lưu được API key ({error}). Chưa có gì bị đổi.",
	ConnectTitle:       "Kết nối ugrammar?",
	ConnectBody:        "Một liên kết muốn ugrammar gửi chữ cần kiểm tra tới {endpoint} bằng license key mới. Việc này thay engine và API key hiện tại. Chỉ kết nối nếu bạn vừa bấm Kết nối trên trang tài khoản.",
	ConnectOk:          "Kết nối",
	Cancel:             "Huỷ",
	ClaudeLogin:        "Claude chưa đăng nhập trên máy này. Mở Terminal, chạy `claude` rồi gõ /login",
	ClaudeLimit:        "Gói Claude của bạn đã hết lượt dùng lúc này ({msg})",
	ClaudeMissing:      "Không tìm thấy Claude Code. Hãy cài đặt, hoặc nhập đường dẫn trong Cài đặt",
	ClaudeModel:        "Tài khoản Claude không dùng được model “{model}”. Chọn model khác trong Cài đặt (haiku, sonnet…)",
	ClaudeTimeout:      "Claude không trả lời ({msg}). Hãy kiểm tra kết nối mạng",
	AutoCheckFailed:    "Tự kiểm tra khi gõ đang không chạy: {msg}",
}

// For returns the table for a language; English until one is picked.
func For(l Lang) *Strings {
	if l == VI {
		return &vietnamese
	}
	return &english
}

// Fill replaces each {name} in template; pairs are name, value, name, value…
func Fill(template string, pairs ...string) string {
	for i := 0; i+1 < len(pairs); i += 2 {
		template = strings.ReplaceAll(template, "{"+pairs[i]+"}", pairs[i+1])
	}
	return template
}
