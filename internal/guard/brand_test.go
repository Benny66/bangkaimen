package guard

import (
	"bytes"
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// 护栏：品牌资产只有唯一母版，派生产物不得静默漂移
//
// 唯一真相：assets/brand/logo.svg。
// 以下文件必须与母版逐字节一致，且图标尺寸固定：
//   - frontend/src/assets/logo.svg、h5/src/assets/logo.svg、h5/public/favicon.svg
//   - build/appicon.png（1024×1024）
//   - h5/public/{favicon-32.png,apple-touch-icon.png,icon-192.png,icon-512.png}
//   - docs/images/logo.png（512×512）
//   - build/darwin/icons.icns、build/windows/icon.ico 必须存在且头部合法
//
// 解析到 0 个结果/文件缺失必须报错，不静默放行。
// ---------------------------------------------------------------------------

func TestBrandAssetsStayInSync(t *testing.T) {
	root := projectRoot()
	masterPath := filepath.Join(root, "assets", "brand", "logo.svg")
	master, err := os.ReadFile(masterPath)
	if err != nil {
		t.Fatalf("读取品牌母版失败: %v（母版必须存在于 assets/brand/logo.svg）", err)
	}
	if len(bytes.TrimSpace(master)) == 0 {
		t.Fatal("品牌母版 assets/brand/logo.svg 为空")
	}
	if !bytes.Contains(master, []byte(`viewBox="0 0 1024 1024"`)) {
		t.Fatal("品牌母版缺少 1024×1024 viewBox——母版画布规格变更时请同步更新护栏")
	}

	copies := []string{
		"frontend/src/assets/logo.svg",
		"h5/src/assets/logo.svg",
		"h5/public/favicon.svg",
	}
	for _, rel := range copies {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Errorf("缺少派生 SVG %s: %v（请运行 make brand-assets）", rel, err)
			continue
		}
		if !bytes.Equal(data, master) {
			t.Errorf("派生 SVG %s 与母版不一致——请运行 make brand-assets，禁止手改派生产物", rel)
		}
	}

	pngs := []struct {
		rel  string
		w, h int
	}{
		{"build/appicon.png", 1024, 1024},
		{"h5/public/favicon-32.png", 32, 32},
		{"h5/public/apple-touch-icon.png", 180, 180},
		{"h5/public/icon-192.png", 192, 192},
		{"h5/public/icon-512.png", 512, 512},
		{"docs/images/logo.png", 512, 512},
	}
	for _, want := range pngs {
		f, err := os.Open(filepath.Join(root, filepath.FromSlash(want.rel)))
		if err != nil {
			t.Errorf("缺少品牌 PNG %s: %v（请运行 make brand-assets）", want.rel, err)
			continue
		}
		cfg, err := png.DecodeConfig(f)
		_ = f.Close()
		if err != nil {
			t.Errorf("品牌 PNG %s 无法解码: %v", want.rel, err)
			continue
		}
		if cfg.Width != want.w || cfg.Height != want.h {
			t.Errorf("品牌 PNG %s 尺寸 = %d×%d，期望 %d×%d", want.rel, cfg.Width, cfg.Height, want.w, want.h)
		}
	}

	icnsPath := filepath.Join(root, "build", "darwin", "icons.icns")
	icns, err := os.ReadFile(icnsPath)
	if err != nil {
		t.Errorf("缺少 macOS 图标 build/darwin/icons.icns: %v（请运行 make brand-assets）", err)
	} else if len(icns) < 8 || !bytes.Equal(icns[:4], []byte("icns")) {
		t.Error("build/darwin/icons.icns 头部不是合法 icns 格式——图标可能未正确生成")
	}

	icoPath := filepath.Join(root, "build", "windows", "icon.ico")
	ico, err := os.ReadFile(icoPath)
	if err != nil {
		t.Errorf("缺少 Windows 图标 build/windows/icon.ico: %v（请运行 make brand-assets）", err)
	} else if len(ico) < 6 || !bytes.Equal(ico[:4], []byte{0x00, 0x00, 0x01, 0x00}) {
		t.Error("build/windows/icon.ico 头部不是合法 ICO 格式——图标可能未正确生成")
	}

	if _, err := os.Stat(filepath.Join(root, "scripts", "sync-brand-assets.sh")); err != nil {
		t.Errorf("缺少品牌资产同步脚本 scripts/sync-brand-assets.sh: %v", err)
	}
}

// TestH5BrandAssetsWired 校验手机 H5 的 favicon/manifest 引用与登录页/顶栏品牌资产接线。
// 接线漏了不会报错、只会退回默认图标，所以必须由护栏兜住。
func TestH5BrandAssetsWired(t *testing.T) {
	root := projectRoot()

	htmlPath := filepath.Join(root, "h5", "index.html")
	html, err := os.ReadFile(htmlPath)
	if err != nil {
		t.Fatalf("读取 h5/index.html 失败: %v", err)
	}
	for _, ref := range []string{
		`href="/favicon.svg"`,
		`href="/favicon-32.png"`,
		`href="/apple-touch-icon.png"`,
		`href="/manifest.webmanifest"`,
	} {
		if !strings.Contains(string(html), ref) {
			t.Errorf("h5/index.html 缺少品牌资源引用 %s", ref)
		}
	}

	manifestPath := filepath.Join(root, "h5", "public", "manifest.webmanifest")
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("读取 h5/public/manifest.webmanifest 失败: %v", err)
	}
	var manifest struct {
		Name      string `json:"name"`
		ShortName string `json:"short_name"`
		StartURL  string `json:"start_url"`
		Display   string `json:"display"`
		Icons     []struct {
			Src   string `json:"src"`
			Sizes string `json:"sizes"`
			Type  string `json:"type"`
		} `json:"icons"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatalf("manifest.webmanifest 不是合法 JSON: %v", err)
	}
	if manifest.Name != "帮开门" || manifest.ShortName != "帮开门" {
		t.Errorf("manifest 名称不符: name=%q short_name=%q", manifest.Name, manifest.ShortName)
	}
	if manifest.StartURL == "" || manifest.Display == "" {
		t.Error("manifest 缺少 start_url 或 display")
	}
	if len(manifest.Icons) == 0 {
		t.Fatal("manifest 未声明任何图标——图标引用不能静默缺失")
	}
	for _, icon := range manifest.Icons {
		if !strings.HasPrefix(icon.Src, "/") {
			t.Errorf("manifest 图标路径 %q 必须以 / 开头", icon.Src)
			continue
		}
		iconFile := filepath.Join(root, "h5", "public", filepath.FromSlash(strings.TrimPrefix(icon.Src, "/")))
		if _, err := os.Stat(iconFile); err != nil {
			t.Errorf("manifest 引用的图标 %s 不存在: %v", icon.Src, err)
		}
	}

	for _, rel := range []string{
		"h5/src/components/LoginView.vue",
		"h5/src/App.vue",
	} {
		src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Errorf("读取 %s 失败: %v", rel, err)
			continue
		}
		if !strings.Contains(string(src), "assets/logo.svg") {
			t.Errorf("%s 未引用派生品牌资产 assets/logo.svg——H5 品牌接线可能已丢失", rel)
		}
	}
}

// TestDesktopBrandAssetsWired 校验桌面端登录页/主界面/设置页/侧栏都接入 BrandMark，
// 避免某处仍残留 emoji 门或占位标识而无人察觉。
func TestDesktopBrandAssetsWired(t *testing.T) {
	root := projectRoot()

	componentPath := filepath.Join(root, "frontend", "src", "components", "BrandMark.vue")
	component, err := os.ReadFile(componentPath)
	if err != nil {
		t.Fatalf("缺少桌面品牌组件 frontend/src/components/BrandMark.vue: %v", err)
	}
	if !strings.Contains(string(component), "assets/logo.svg") {
		t.Error("BrandMark.vue 未引用派生品牌资产 assets/logo.svg")
	}

	required := []string{
		"frontend/src/views/DoorLogin.vue",
		"frontend/src/views/DoorDashboard.vue",
		"frontend/src/components/DoorSettingsPanel.vue",
		"frontend/src/layouts/AppShell.vue",
	}
	for _, rel := range required {
		src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Errorf("读取 %s 失败: %v", rel, err)
			continue
		}
		if !strings.Contains(string(src), "BrandMark") {
			t.Errorf("%s 未接入 BrandMark——桌面端品牌接线可能已丢失", rel)
		}
	}

	login, err := os.ReadFile(filepath.Join(root, "frontend", "src", "views", "DoorLogin.vue"))
	if err == nil && strings.Contains(string(login), "🚪") {
		t.Error("DoorLogin.vue 仍包含 emoji 门占位，应使用 BrandMark")
	}
}
