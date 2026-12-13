"use client";
import { useCallback, useEffect, useRef, useState } from "react";
import { Card, DataTable } from "../../components/ingot/shell/kit";

// Site trafiği (bkz. docs/trafik.md). Veri: GET /traffic/sites?days=7|30|90 ve GET /sites/{id}/traffic?days=...
// Kaynak Caddy erişim günlüğüdür (ajan okur, panel günlük toplam tutar). IP adresi, User-Agent ve sorgu dizgesi hiçbir yerde yoktur.
const num = (n) => (n || 0).toLocaleString();
const bytes = (n) => (n >= 1073741824 ? (n / 1073741824).toFixed(2) + " GB" : n >= 1048576 ? (n / 1048576).toFixed(1) + " MB" : n >= 1024 ? Math.round(n / 1024) + " KB" : (n || 0) + " B");
const pct = (a, b) => (b ? (a * 100 / b).toFixed(1) + "%" : "–");
const CLS = [["s2xx", "2xx", "#16a34a"], ["s3xx", "3xx", "#2563eb"], ["s4xx", "4xx", "#d97706"], ["s5xx", "5xx", "#dc2626"], ["other", "Diğer", "#9ca3af"]];
// Karşılaştırma tam günlerle (bugün hariç son N gün / önceki N gün); 90 günde sunucu null döner (önceki dönem saklama dışında).
const delta = (r) => (r.prev_requests > 0 && r.cmp_requests != null ? ((r.cmp_requests - r.prev_requests) * 100 / r.prev_requests) : null);

export default function SiteTraffic({ ui, api, sites }) {
  const { PageHeader, Btn, Note, Pill } = ui;
  const [days, setDays] = useState(7);
  const [list, setList] = useState(undefined); // undefined: yükleniyor, null: hata
  const [sel, setSel] = useState(null);
  const [det, setDet] = useState(undefined);
  const alive = useRef(true);
  const gen = useRef(0);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);

  const load = useCallback(async () => {
    try { const r = await api("/traffic/sites?days=" + days); if (alive.current) setList(r); } catch (e) { if (alive.current) setList(null); }
  }, [api, days]);
  useEffect(() => { load(); }, [load]);

  const view = ((list && list.sites) || []).filter((r) => sites.some((s) => s.id === r.site_id));
  useEffect(() => { if (!sel && view.length) setSel(view[0].site_id); }, [view.length]); // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => {
    if (!sel) return;
    const my = ++gen.current;
    setDet(undefined);
    api("/sites/" + sel + "/traffic?days=" + days).then((r) => { if (alive.current && gen.current === my) setDet(r); }).catch(() => { if (alive.current && gen.current === my) setDet(null); });
  }, [api, sel, days]);

  const columns = [
    { key: "d", label: "Site", sort: (r) => r.domain, render: (r) => <button type="button" style={{ background: "none", border: 0, padding: 0, cursor: "pointer", font: "inherit", fontWeight: r.site_id === sel ? 700 : 600, color: "inherit", textDecoration: "underline", textUnderlineOffset: 3 }} onClick={() => setSel(r.site_id)}>{r.domain}</button> },
    { key: "r", label: "İstek", sort: (r) => r.requests, render: (r) => num(r.requests) },
    { key: "c", label: "Önceki döneme göre", sort: (r) => delta(r) ?? -1e9, render: (r) => { const d = delta(r); return d === null ? "–" : (d > 0 ? "+" : "") + d.toFixed(0) + "%"; } },
    { key: "b", label: "Bant genişliği", sort: (r) => r.bytes, render: (r) => bytes(r.bytes) },
    { key: "2", label: "2xx", sort: (r) => r.s2xx, render: (r) => num(r.s2xx) },
    { key: "3", label: "3xx", sort: (r) => r.s3xx, render: (r) => num(r.s3xx) },
    { key: "4", label: "4xx", sort: (r) => r.s4xx, render: (r) => (r.s4xx ? <Pill tone="warn">{num(r.s4xx)}</Pill> : 0) },
    { key: "5", label: "5xx", sort: (r) => r.s5xx, render: (r) => (r.s5xx ? <Pill tone="neg">{num(r.s5xx)}</Pill> : 0) },
  ];
  const t = det && det.totals;
  const maxDay = det && det.series ? Math.max(1, ...det.series.map((d) => d.requests)) : 1;
  const domain = view.find((r) => r.site_id === sel)?.domain || "Site";

  return <>
    <PageHeader title="Site trafiği" sub="Her site için istek sayısı, durum kodu dağılımı, bant genişliği, en çok istenen yollar ve günlük seri. Günlük toplamlar 90 gün saklanır." actions={<Btn onClick={load}>Yenile</Btn>} />
    {list && list.known && !list.enabled && <Note>Erişim günlüğü kapalı, bu yüzden yeni veri toplanmıyor. Güvenlik duvarı sayfasından “WordPress giriş koruması”nı açınca Caddy erişim günlüğü tutulur ve istatistikler birkaç dakika içinde görünmeye başlar.</Note>}
    {list && list.gap_at ? <Note><span>Erişim günlüğü toplamadan önce döndüğünde bazı istekler sayılamamış olabilir (yoğun sitelerde olur). Son olası kayıp:</span> <b>{new Date(list.gap_at * 1000).toLocaleString()}</b></Note> : null}
    <Note>Veri Caddy erişim günlüğünden 5 dakikada bir toplanır; günler UTC'dir ve bugünün sayısı gün bitene kadar artar. Bant genişliği yanıt gövdesinin baytıdır (üst bilgiler ve gelen veri hariç). Alt alan adları ve “www” ana siteye katılır; park/ek alan adları katılmaz. IP adresi, tarayıcı bilgisi ve adresteki sorgu dizgesi saklanmaz; bot ya da IP analizi için Günlükler ekranına bakın.</Note>
    <div style={{ display: "flex", gap: 8, margin: "12px 0" }}>
      {[[7, "7 gün"], [30, "30 gün"], [90, "90 gün"]].map(([d, l]) => <Btn key={d} onClick={() => setDays(d)} style={d === days ? { fontWeight: 700 } : undefined}>{l}</Btn>)}
    </div>
    {list && list.sites && (list.compare ? <Note>“Önceki döneme göre” sütunu bugünü saymaz: seçilen gün sayısı kadar son tam gün (bugün hariç), ondan önceki aynı uzunluktaki dönemle karşılaştırılır.</Note> : <Note>90 günlük görünümde önceki dönem 90 günlük saklama süresinin dışında kaldığından karşılaştırma gösterilmez.</Note>)}
    <Card title="Siteler">
      {list === undefined ? <Note>Yükleniyor…</Note> : list === null ? <Note>Trafik okunamadı.</Note> : view.length === 0 ? <Note>Henüz site yok.</Note> :
        <DataTable columns={columns} rows={view.map((r) => ({ ...r, id: String(r.site_id) }))} />}
    </Card>
    {sel && <Card title={domain + " — ayrıntı"} sub="Çubuk yüksekliği o günkü istek sayısıdır; renkler durum kodu sınıflarıdır.">
      {det === undefined ? <Note>Yükleniyor…</Note> : det === null ? <Note>Ayrıntı okunamadı.</Note> : t.requests === 0 ? <Note>Bu aralıkta kayıtlı istek yok.</Note> : <>
        <div style={{ display: "flex", gap: 24, flexWrap: "wrap", marginBottom: 12 }}>
          <span>İstek: <b>{num(t.requests)}</b></span>
          <span>Bant genişliği: <b>{bytes(t.bytes)}</b></span>
          <span>Hata (5xx): <b>{pct(t.s5xx, t.requests)}</b></span>
          <span>İstek başına ort.: <b>{bytes(Math.round(t.bytes / t.requests))}</b></span>
        </div>
        <div style={{ display: "flex", height: 14, borderRadius: 4, overflow: "hidden", marginBottom: 8 }} aria-label="Durum kodu dağılımı">
          {CLS.filter(([k]) => t[k] > 0).map(([k, , c]) => <div key={k} title={k} style={{ width: (t[k] * 100 / t.requests) + "%", background: c }} />)}
        </div>
        <div style={{ display: "flex", gap: 16, flexWrap: "wrap", marginBottom: 16 }}>
          {CLS.map(([k, l, c]) => <span key={k} style={{ display: "inline-flex", alignItems: "center", gap: 6 }}><i style={{ width: 10, height: 10, borderRadius: 2, background: c, display: "inline-block" }} /><span>{l}</span><b>{num(t[k])}</b><span>({pct(t[k], t.requests)})</span></span>)}
        </div>
        <div style={{ display: "flex", alignItems: "flex-end", gap: 2, height: 96, marginBottom: 4 }} aria-label="Günlük istek">
          {det.series.map((d) => <div key={d.day} title={d.day + " · " + num(d.requests) + " · " + bytes(d.bytes)} style={{ flex: 1, minWidth: 2, height: Math.max(2, d.requests / maxDay * 96), display: "flex", flexDirection: "column-reverse", borderRadius: 2, overflow: "hidden", opacity: d.requests ? 1 : 0.25, background: d.requests ? undefined : "#9ca3af" }}>
            {CLS.map(([k, , c]) => (d[k] ? <div key={k} style={{ height: (d[k] * 100 / d.requests) + "%", background: c }} /> : null))}
          </div>)}
        </div>
        <div style={{ display: "flex", justifyContent: "space-between", marginBottom: 16, fontSize: 12, opacity: 0.7 }}><span>{det.from}</span><span>{det.to}</span></div>
        <h4 style={{ margin: "0 0 8px" }}>En çok istenen yollar</h4>
        {det.top_paths.length === 0 ? <Note>Bu aralıkta yol kaydı yok.</Note> : <>
          <DataTable columns={[
            { key: "p", label: "Yol", sort: (r) => r.path, render: (r) => <code style={{ wordBreak: "break-all" }}>{r.path}</code> },
            { key: "r", label: "İstek", sort: (r) => r.requests, render: (r) => num(r.requests) },
            { key: "s", label: "Pay", sort: (r) => r.share, render: (r) => r.share.toFixed(1) + "%" },
            { key: "b", label: "Bant genişliği", sort: (r) => r.bytes, render: (r) => bytes(r.bytes) },
          ]} rows={det.top_paths.map((r) => ({ ...r, id: r.path }))} />
          <Note>Yollar sorgu dizgesi olmadan sayılır; her gün için en çok istenen ilk 100 yol saklanır, liste bu yüzden yaklaşıktır.</Note>
        </>}
      </>}
    </Card>}
  </>;
}
