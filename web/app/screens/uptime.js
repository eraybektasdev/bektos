"use client";
import { useCallback, useEffect, useRef, useState } from "react";
import { Card, DataTable } from "../../components/ingot/shell/kit";

// Erişilebilirlik geçmişi (bkz. docs/uptime.md). Veri: GET /uptime, GET /sites/{id}/uptime?days=1|7|30.
// Ölçüm sunucunun kendi yoklamasıdır (dakikada bir); dış ağdan ölçüm değildir.
const pct = (v, n) => (n ? (v >= 99.995 ? "100" : v.toFixed(2)) + "%" : "–");
const when = (ts) => (ts ? new Date(ts * 1000).toLocaleString() : "–");
const tone = (v, n) => (!n ? "" : v >= 99.9 ? "pos" : v >= 99 ? "warn" : "neg");

export default function Uptime({ ui, api, sites }) {
  const { PageHeader, Btn, Note, Pill } = ui;
  const [rows, setRows] = useState(undefined); // undefined: yükleniyor, null: hata
  const [sel, setSel] = useState(null);
  const [days, setDays] = useState(1);
  const [det, setDet] = useState(undefined);
  const alive = useRef(true);
  const gen = useRef(0);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);

  const load = useCallback(async () => {
    try { const r = await api("/uptime"); if (alive.current) setRows(r.sites || []); } catch (e) { if (alive.current) setRows(null); }
  }, [api]);
  useEffect(() => { load(); }, [load]);

  useEffect(() => {
    if (!sel) return;
    const my = ++gen.current;
    setDet(undefined);
    api("/sites/" + sel + "/uptime?days=" + days).then((r) => { if (alive.current && gen.current === my) setDet(r); }).catch(() => { if (alive.current && gen.current === my) setDet(null); });
  }, [api, sel, days]);

  const view = (rows || []).filter((r) => sites.some((s) => s.id === r.site_id));
  const columns = [
    { key: "d", label: "Site", sort: (r) => r.domain, render: (r) => <button type="button" style={{ background: "none", border: 0, padding: 0, cursor: "pointer", font: "inherit", fontWeight: 600, color: "inherit", textDecoration: "underline", textUnderlineOffset: 3 }} onClick={() => setSel(r.site_id)}>{r.domain}</button> },
    { key: "s", label: "Durum", sort: (r) => (r.status !== "active" ? 2 : r.up ? 1 : 0), render: (r) => r.status !== "active" ? <Pill>Askıda</Pill> : r.up ? <Pill tone="pos">Açık</Pill> : <Pill tone="neg">Kapalı</Pill> },
    { key: "p1", label: "24 saat", sort: (r) => r.pct_24h, render: (r) => <Pill tone={tone(r.pct_24h, r.checks_24h)}>{pct(r.pct_24h, r.checks_24h)}</Pill> },
    { key: "p7", label: "7 gün", sort: (r) => r.pct_7d, render: (r) => pct(r.pct_7d, r.checks_24h) },
    { key: "p30", label: "30 gün", sort: (r) => r.pct_30d, render: (r) => pct(r.pct_30d, r.checks_24h) },
    { key: "ms", label: "Ort. yanıt", sort: (r) => r.avg_ms, render: (r) => (r.checks_24h ? r.avg_ms + " ms" : "–") },
    { key: "i", label: "Kesinti (7 gün)", sort: (r) => r.incidents_7d, render: (r) => r.incidents_7d },
  ];
  const st = det?.stats;
  const maxMs = st ? Math.max(1, ...st.series.map((b) => b.avg_ms)) : 1;

  return <>
    <PageHeader title="Çalışma süresi" sub="Sitelerin dakikalık erişilebilirlik yoklaması: çalışma yüzdesi, yanıt süresi ve kesintiler. 30 gün saklanır." actions={<Btn onClick={load}>Yenile</Btn>} />
    <Note>Ölçüm bu sunucudaki Caddy'ye yapılır; internetin dışından erişilebilirliği (DNS, bağlantı kesintisi) göstermez. İki ardışık başarısız yoklama kesinti sayılır ve Bildirimler'e düşer.</Note>
    <Card title="Siteler">
      {rows === undefined ? <Note>Yükleniyor…</Note> : rows === null ? <Note>Geçmiş okunamadı.</Note> : view.length === 0 ? <Note>Henüz yoklama yok. İzleyici ilk yoklamayı sunucu açıldıktan 90 saniye sonra yapar.</Note> :
        <DataTable columns={columns} rows={view.map((r) => ({ ...r, id: String(r.site_id) }))} />}
    </Card>
    {sel && <Card title={(view.find((r) => r.site_id === sel)?.domain || "Site") + " — ayrıntı"} sub="Dilimler eşit aralıklıdır; çubuk yüksekliği ortalama yanıt süresidir, kırmızı dilimde başarısız yoklama vardır.">
      <div style={{ display: "flex", gap: 8, marginBottom: 12 }}>
        {[[1, "24 saat"], [7, "7 gün"], [30, "30 gün"]].map(([d, l]) => <Btn key={d} onClick={() => setDays(d)} style={d === days ? { fontWeight: 700 } : undefined}>{l}</Btn>)}
      </div>
      {det === undefined ? <Note>Yükleniyor…</Note> : det === null ? <Note>Ayrıntı okunamadı.</Note> : st.checks === 0 ? <Note>Bu aralıkta yoklama yok.</Note> : <>
        <div style={{ display: "flex", gap: 24, flexWrap: "wrap", marginBottom: 12 }}>
          <span>Çalışma: <b>{pct(st.pct, st.checks)}</b></span>
          <span>Yoklama: <b>{st.checks}</b> ({st.fails} başarısız)</span>
          <span>Ort. yanıt: <b>{st.avg_ms} ms</b></span>
          <span>p95: <b>{st.p95_ms} ms</b></span>
        </div>
        <div style={{ display: "flex", alignItems: "flex-end", gap: 2, height: 64, marginBottom: 16 }} aria-label="Yanıt süresi">
          {st.series.map((b) => <div key={b.t} title={new Date(b.t * 1000).toLocaleString() + " · " + pct(b.pct, b.checks) + " · " + b.avg_ms + " ms"} style={{ flex: 1, minWidth: 2, height: Math.max(4, (b.avg_ms / maxMs) * 64), borderRadius: 2, background: b.fails ? "var(--fu-danger, #dc2626)" : "var(--fu-primary, #2563eb)" }} />)}
        </div>
        {st.incidents.length === 0 ? <Note>Bu aralıkta kesinti yok.</Note> :
          <DataTable columns={[
            { key: "a", label: "Başladı", sort: (r) => r.start, render: (r) => when(r.start) },
            { key: "b", label: "Bitti", sort: (r) => r.end, render: (r) => (r.end ? when(r.end) : <Pill tone="neg">sürüyor</Pill>) },
            { key: "m", label: "Süre", sort: (r) => r.minutes, render: (r) => r.minutes + " dk" },
            { key: "e", label: "Neden", render: (r) => r.err || "–" },
          ]} rows={[...st.incidents].reverse().map((r) => ({ ...r, id: String(r.start) }))} />}
      </>}
    </Card>}
  </>;
}
