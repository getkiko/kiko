package main

import (
	"crypto/x509"
	"html/template"
	"net/http"
	"strings"
)

// The download page is self-contained HTML with no scripts or external resources; dynamic content is escaped by html/template.

type mitmSharePageData struct {
	CommonName    string
	Fingerprint   string
	NotBefore     string
	NotAfter      string
	Open          string
	AndroidIntent template.URL
}

var mitmSharePageTemplate = template.Must(template.New("share").Parse("<!doctype html>\n<html lang=\"en\"><head><meta charset=\"utf-8\">\n<meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">\n<meta name=\"color-scheme\" content=\"light dark\">\n<title>Kiko Root Certificate</title>\n<style>\n:root{--bg:#f5f5f7;--card:#fff;--text:#1d1d1f;--sub:#6e6e73;--line:#d2d2d7;--accent:#0a64d8;--onaccent:#fff;--code:#f0f0f3}\n@media(prefers-color-scheme:dark){:root{--bg:#000;--card:#1c1c1e;--text:#f5f5f7;--sub:#a1a1a6;--line:#3a3a3c;--accent:#4c9cff;--onaccent:#00122b;--code:#2c2c2e}}\n*{box-sizing:border-box}\nbody{margin:0;background:var(--bg);color:var(--text);font:15px/1.5 -apple-system,BlinkMacSystemFont,\"Segoe UI\",Roboto,\"PingFang SC\",\"Microsoft YaHei\",sans-serif}\nmain{max-width:640px;margin:0 auto;padding:20px 16px 40px}\nh1{font-size:22px;margin:8px 0 16px}\nsection,details{background:var(--card);border:1px solid var(--line);border-radius:14px;padding:14px 16px;margin:0 0 12px}\nsummary{font-weight:600;cursor:pointer}\ndl{margin:0;display:grid;grid-template-columns:auto 1fr;gap:6px 12px}\ndt{color:var(--sub)}dd{margin:0;min-width:0}\n.mono{font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;font-size:13px;word-break:break-all}\n.files{display:flex;flex-wrap:wrap;gap:8px}\n.files a,.btn{display:inline-block;min-height:44px;line-height:44px;padding:0 18px;border-radius:22px;background:var(--accent);color:var(--onaccent);text-decoration:none;font-weight:600}\n.files a.alt{background:transparent;color:var(--accent);border:1px solid var(--accent);line-height:42px}\nol{margin:10px 0 0;padding-left:22px}li{margin:4px 0}\npre{margin:6px 0;padding:8px 10px;background:var(--code);border-radius:8px;overflow-x:auto;font-size:13px}\n.note{color:var(--sub);font-size:13px;margin:8px 0 0}\n</style></head><body><main>\n<h1>Kiko Root Certificate</h1>\n<section><dl>\n<dt>Name</dt><dd>{{.CommonName}}</dd>\n<dt>SHA-256</dt><dd class=\"mono\">{{.Fingerprint}}</dd>\n<dt>Valid</dt><dd>{{.NotBefore}} to {{.NotAfter}}</dd>\n</dl></section>\n<section><div class=\"files\">\n<a href=\"ca.mobileconfig\">iOS profile</a>\n<a href=\"ca.crt\">Android .crt</a>\n<a href=\"ca.cer\" class=\"alt\">.cer</a>\n<a href=\"ca.pem\" class=\"alt\">.pem</a>\n<a href=\"ca.p12\" class=\"alt\">.p12</a>\n</div></section>\n<details{{if eq .Open \"ios\"}} open{{end}}><summary>iPhone / iPad</summary><ol>\n<li>Download the profile and allow it.</li>\n<li>Settings &gt; General &gt; VPN &amp; Device Management, install “Kiko Root CA”.</li>\n<li>Settings &gt; General &gt; About &gt; Certificate Trust Settings, turn on full trust for “Kiko Root CA”.</li>\n</ol></details>\n<details{{if eq .Open \"android\"}} open{{end}}><summary>Android</summary><ol>\n<li>Download the .crt file.</li>\n<li>Settings &gt; Security &gt; Encryption &amp; credentials &gt; Install a certificate &gt; CA certificate, choose the file.</li>\n</ol>\n<p><a class=\"btn\" href=\"{{.AndroidIntent}}\">Open security settings</a></p>\n<p class=\"note\">Apps targeting API 24 or later do not trust user-installed CAs by default.</p></details>\n<details{{if eq .Open \"macos\"}} open{{end}}><summary>macOS</summary><ol>\n<li>Download the .cer, double-click to add it to the “System” keychain, and set it to Always Trust.</li>\n</ol>\n<pre>sudo security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain \"Kiko Root CA.cer\"</pre></details>\n<details{{if eq .Open \"windows\"}} open{{end}}><summary>Windows</summary><ol>\n<li>Download the .cer and run as administrator:</li>\n</ol>\n<pre>certutil -addstore -f Root \"Kiko Root CA.cer\"</pre></details>\n<details{{if eq .Open \"linux\"}} open{{end}}><summary>Linux</summary><ol>\n<li>Download the .crt, then run:</li>\n</ol>\n<pre>sudo cp \"Kiko Root CA.crt\" /usr/local/share/ca-certificates/kiko-root-ca.crt\nsudo update-ca-certificates</pre>\n<pre>sudo cp \"Kiko Root CA.crt\" /etc/pki/ca-trust/source/anchors/kiko-root-ca.crt\nsudo update-ca-trust</pre></details>\n</main></body></html>\n"))

// mitmShareOS picks the platform expanded by default from the User-Agent; it returns empty when it cannot tell.
func mitmShareOS(ua string) string {
	switch {
	case strings.Contains(ua, "iPhone"), strings.Contains(ua, "iPad"), strings.Contains(ua, "iPod"):
		return "ios"
	case strings.Contains(ua, "Android"):
		return "android"
	case strings.Contains(ua, "Windows"):
		return "windows"
	case strings.Contains(ua, "Macintosh"), strings.Contains(ua, "Mac OS X"):
		return "macos"
	case strings.Contains(ua, "Linux"), strings.Contains(ua, "X11"):
		return "linux"
	}
	return ""
}

func mitmShareFingerprint(fp string) string {
	fp = strings.ToUpper(fp)
	var parts []string
	for i := 0; i+2 <= len(fp); i += 2 {
		parts = append(parts, fp[i:i+2])
	}
	return strings.Join(parts, " ")
}

func (s *server) mitmSharePage(w http.ResponseWriter, r *http.Request, root *x509.Certificate) {
	data := mitmSharePageData{
		CommonName:    root.Subject.CommonName,
		Fingerprint:   mitmShareFingerprint(certFingerprint(root.Raw)),
		NotBefore:     root.NotBefore.UTC().Format("2006-01-02"),
		NotAfter:      root.NotAfter.UTC().Format("2006-01-02"),
		Open:          mitmShareOS(r.UserAgent()),
		AndroidIntent: template.URL("intent:#Intent;action=android.settings.SECURITY_SETTINGS;end"),
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Method == http.MethodHead {
		return
	}
	_ = mitmSharePageTemplate.Execute(w, data)
}
