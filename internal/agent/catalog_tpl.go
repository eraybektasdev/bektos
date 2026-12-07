package agent

import (
	"html"
	"strings"
)

// Katalogdaki statik şablonlar panelin içinde gömülüdür: ağ erişimi yok, dışarıdan içerik yok. Yer tutucular
// ({{TITLE}}, {{DOMAIN}}) HTML kaçışlı yazılır; ikisi de doğrulanmış girdiden gelir.

const tplLanding = `<!doctype html>
<html lang="tr"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{TITLE}}</title>
<style>
:root{--ink:#14181f;--mute:#5b6472;--line:#e4e7ec;--accent:#2457d6}
*{box-sizing:border-box}body{margin:0;font-family:system-ui,-apple-system,"Segoe UI",sans-serif;color:var(--ink);line-height:1.6}
header,section,footer{max-width:62rem;margin:0 auto;padding:2.5rem 1.25rem}
.hero{padding-top:5rem;padding-bottom:3rem}.hero h1{font-size:clamp(2rem,6vw,3.4rem);line-height:1.1;margin:0 0 1rem}
.hero p{font-size:1.15rem;color:var(--mute);max-width:36rem;margin:0 0 1.5rem}
a.btn{display:inline-block;background:var(--accent);color:#fff;text-decoration:none;padding:.8rem 1.4rem;border-radius:.6rem;font-weight:600}
.grid{display:grid;gap:1rem;grid-template-columns:repeat(auto-fit,minmax(14rem,1fr))}
.card{border:1px solid var(--line);border-radius:.8rem;padding:1.25rem}.card h3{margin:0 0 .4rem}.card p{margin:0;color:var(--mute)}
footer{color:var(--mute);border-top:1px solid var(--line);font-size:.9rem}
</style></head>
<body>
<header class="hero"><h1>{{TITLE}}</h1><p>Buraya işinizi anlatan kısa bir cümle yazın. Bu sayfayı kendi metinlerinizle değiştirmeniz yeterli.</p><a class="btn" href="#iletisim">İletişime geçin</a></header>
<section><div class="grid">
<div class="card"><h3>Birinci özellik</h3><p>Sunduğunuz hizmeti ya da ürünü bir iki cümleyle anlatın.</p></div>
<div class="card"><h3>İkinci özellik</h3><p>Müşterilerinizin sizi neden seçeceğini yazın.</p></div>
<div class="card"><h3>Üçüncü özellik</h3><p>Fiyat, hız ya da destek gibi öne çıkan bir konu ekleyin.</p></div>
</div></section>
<section id="iletisim"><h2>İletişim</h2><p>E-posta, telefon ve adres bilgilerinizi buraya yazın.</p></section>
<footer>© {{DOMAIN}}</footer>
</body></html>
`

const tplSoon = `<!doctype html>
<html lang="tr"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="robots" content="noindex,nofollow">
<title>{{TITLE}} — yakında</title>
<style>
body{margin:0;min-height:100vh;display:grid;place-items:center;font-family:system-ui,-apple-system,"Segoe UI",sans-serif;background:#0f1722;color:#e8ecf3;text-align:center}
main{padding:2rem;max-width:34rem}h1{font-size:clamp(2rem,7vw,3.2rem);margin:0 0 .75rem}p{color:#9aa6b8;font-size:1.1rem;margin:0}
small{display:block;margin-top:2rem;color:#6b778a}
</style></head>
<body><main><h1>{{TITLE}}</h1><p>Çok yakında burada olacağız. Hazırlıklar sürüyor.</p><small>{{DOMAIN}}</small></main></body></html>
`

// catalogTemplate: şablon kimliğine göre dosyalar (yol -> içerik). Bilinmeyen kimlik ok=false.
func catalogTemplate(id, title, domain string) (map[string]string, bool) {
	var body string
	switch id {
	case "landing":
		body = tplLanding
	case "soon":
		body = tplSoon
	default:
		return nil, false
	}
	if title == "" {
		title = domain
	}
	r := strings.NewReplacer("{{TITLE}}", html.EscapeString(title), "{{DOMAIN}}", html.EscapeString(domain))
	return map[string]string{"index.html": r.Replace(body)}, true
}
