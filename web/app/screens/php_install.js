"use client";
import { useCallback, useEffect, useRef, useState } from "react";
import { Card, IconBadge, Icons as I } from "../../components/ingot/shell/kit";
import { promptDialog } from "../dialogs";

// Sunucuya PHP sürümü kurma/kaldırma (yalnız yönetici; bkz. docs/php.md). Veri: GET /system/php, GET /system/php/status;
// işlemler: POST /system/php/install | remove (confirm: php<sürüm>), POST /system/php/repo (confirm: ondrej).
// Kurma/kaldırma arka planda sürer; ilerleme aşamalar halindedir (yüzde yok), iş sürerken 3 sn'de bir yoklanır.
const ACTION = { install: "Kurulum", remove: "Kaldırma", repo_add: "Depo ekleme" };

export default function PhpVersions({ ui, api, onChanged }) {
  const { Btn, Note, Pill } = ui;
  const [data, setData] = useState(undefined); // undefined: yükleniyor, null: okunamadı
  const [msg, setMsg] = useState(null); // { tone, text }
  const [busy, setBusy] = useState(false);
  const alive = useRef(true);
  const prev = useRef("");
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);

  const load = useCallback(async () => {
    try { const r = await api("/system/php"); if (alive.current) setData(r); } catch (e) { if (alive.current) { setData(null); setMsg({ tone: "neg", text: e.message || "PHP sürümleri okunamadı" }); } }
  }, [api]);
  useEffect(() => { load(); }, [load]);

  const running = data?.job?.state === "running";
  useEffect(() => {
    if (!running) return;
    const t = setInterval(async () => {
      try {
        const r = await api("/system/php/status");
        if (!alive.current || !r.job) return;
        setData((d) => (d ? { ...d, job: r.job } : d));
        if (r.job.state !== "running") { await load(); if (alive.current) onChanged?.(); }
      } catch (e) { /* geçici hata: bir sonraki yoklamada yeniden denenir */ }
    }, 3000);
    return () => clearInterval(t);
  }, [running, api, load, onChanged]);

  const start = async (path, body, okText) => {
    setBusy(true); setMsg(null);
    try { const r = await api(path, "POST", body); if (alive.current) { setData(r); setMsg({ tone: "info", text: okText }); } }
    catch (e) { if (alive.current) setMsg({ tone: "neg", text: e.message || "İşlem başlatılamadı" }); }
    finally { if (alive.current) setBusy(false); }
  };
  const install = async (v) => {
    const word = "php" + v.version;
    const typed = await promptDialog("PHP " + v.version + " kurulacak: " + word + "-fpm ve WordPress'in gerektirdiği eklentiler apt ile indirilir (birkaç dakika sürer, diskte yer tutar). Siteleriniz bu sürüme geçmez; varsayılan php komutu da değişmez.\nOnaylamak için aşağıya şunu yazın: " + word, { title: "PHP sürümünü kur", label: word, expect: word, okLabel: "Kur" });
    if (typed) await start("/system/php/install", { version: v.version, confirm: typed }, "Kurulum arka planda başladı; ilerlemeyi aşağıdan izleyin.");
  };
  const remove = async (v) => {
    const word = "php" + v.version;
    const typed = await promptDialog("PHP " + v.version + " kaldırılacak: " + word + " paketleri silinir (ayar dosyaları /etc/php altında kalır). Hiçbir site, webmail ya da Adminer bu sürümü kullanmıyorsa kaldırılır, aksi halde sunucu reddeder.\nOnaylamak için aşağıya şunu yazın: " + word, { title: "PHP sürümünü kaldır", label: word, expect: word, okLabel: "Kaldır", danger: true });
    if (typed) await start("/system/php/remove", { version: v.version, confirm: typed }, "Kaldırma arka planda başladı; ilerlemeyi aşağıdan izleyin.");
  };
  const addRepo = async () => {
    const typed = await promptDialog("Üçüncü taraf bir apt deposu (ppa:ondrej/php, Ondřej Surý) eklenecek. Ubuntu'nun kendi deposu yalnızca bir PHP sürümü sunar; çoklu sürüm bu depodan gelir ve sunucudaki PHP paketleri bu depodan güncellenir. Depoya güvenmek size aittir; bektOS bunu kendiliğinden yapmaz.\nOnaylamak için aşağıya şunu yazın: ondrej", { title: "Ondřej Surý PHP deposunu etkinleştir", label: "ondrej", expect: "ondrej", okLabel: "Etkinleştir", danger: true });
    if (typed) await start("/system/php/repo", { confirm: typed }, "Depo ekleme arka planda başladı; ilerlemeyi aşağıdan izleyin.");
  };

  const job = data?.job;
  const free = data?.disk_free_mb, need = data?.disk_needed_mb;
  const why = (v) => v.installed ? (v.can_remove ? "" : v.remove_block || "") : v.expired ? "güvenlik desteği bitti" : !v.managed ? "" : !v.available ? "depoda yok" : "";
  return <Card title="Sunucu PHP sürümleri" sub="Kurulu çalışma ortamlarını ve kullanılabilir sürümleri yönetin." icon={I.Server} tone="violet">
    <Note>Yeni sürüm kurmak mevcut sitelerin PHP sürümünü değiştirmez. Site bazında geçiş için Site ayarları sekmesini kullanın.</Note>
    {msg && <div className="bk-banner" data-tone={msg.tone}><span>{msg.text}</span></div>}
    {data === undefined && <div className="ig-muted">…</div>}
    {data === null && <div className="bk-banner" data-tone="warn"><span>Sürüm listesi okunamadı</span><button className="ig-ghost" onClick={load}>Yeniden dene</button></div>}
    {data && <>
      {data.repo && !data.repo.enabled && <div className="bk-banner" data-tone="warn">
        <span>{data.repo.ubuntu ? "Ondřej Surý PHP deposu etkin değil: Ubuntu'nun kendi deposu yalnızca bir PHP sürümü sunar, diğer sürümler kurulamaz." : "Bu sunucu Ubuntu değil: panel Ondřej Surý deposunu ekleyemez. Başka sürümler için depoyu kendiniz ekleyin (docs/php.md)."}</span>
        {data.repo.ubuntu && <Btn disabled={busy || running} onClick={addRepo}>Depoyu etkinleştir</Btn>}
      </div>}
      {data.repo?.enabled && <Note>Ondřej Surý PHP deposu etkin.</Note>}
      <div className="bk-php-version-list">
        {(data.versions || []).map((v) => <div key={v.version} className="bk-php-version-card"><header><IconBadge icon={I.Hammer} tone="violet" /><strong>PHP {v.version}</strong></header>
          <span style={{ display: "flex", gap: 6, flexWrap: "wrap", flex: 1, alignItems: "center" }}>
            {v.installed ? <Pill tone="pos">Kurulu</Pill> : <Pill>Kurulu değil</Pill>}
            {v.default && <Pill>Varsayılan</Pill>}
            {v.installed && v.pools > 0 && <Pill>{v.pools + " PHP havuzu"}</Pill>}
            {v.expired && <Pill tone="neg">{"Güvenlik desteği bitti (" + v.eol + ")"}</Pill>}
            {!v.expired && v.eol && <span className="ig-muted">{"Güvenlik desteği: " + v.eol}</span>}
            {!v.installed && v.managed && !v.available && <Pill tone="warn">Depoda yok</Pill>}
            {v.installed && (v.missing || []).length > 0 && <Pill tone="warn">{"WordPress eklentisi eksik: " + v.missing.join(", ")}</Pill>}
            {!v.managed && <span className="ig-muted">panel yönetmiyor</span>}
          </span>
          {why(v) && <span className="ig-muted" style={{ flex: "1 1 220px" }}>{why(v)}</span>}
          <div className="ig-actions">{v.can_install && <Btn kind="primary" disabled={busy || running} onClick={() => install(v)}>Kur</Btn>}
          {v.can_remove && <Btn kind="danger" disabled={busy || running} onClick={() => remove(v)}>Kaldır</Btn>}</div>
        </div>)}
      </div>
      {typeof free === "number" && <Note>{free < 0 ? "Boş disk okunamadı; kurulum başlatılmaz." : `Boş disk: ${free} MB (kurulum için en az ${need} MB gerekir)`}{free >= 0 && free < need ? " — yetersiz, kurulum reddedilir." : ""}</Note>}
      {job && <div className="ig-card" style={{ padding: 12, marginTop: 8 }}>
        <div style={{ display: "flex", gap: 8, alignItems: "center", flexWrap: "wrap" }}>
          <span className="ig-strong">{ACTION[job.action] || "İşlem"}{job.version ? ": PHP " + job.version : ""}</span>
          {job.state === "running" ? <Pill tone="warn">Sürüyor</Pill> : job.state === "done" ? <Pill tone="pos">Tamamlandı</Pill> : <Pill tone="neg">Başarısız</Pill>}
          {job.state === "running" && <span className="ig-muted">{job.step}…</span>}
        </div>
        {(job.steps || []).length > 0 && <ul style={{ margin: "8px 0 0", paddingLeft: 18 }}>{job.steps.map((s, i) => <li key={i}>{s}</li>)}</ul>}
        {job.error && <div className="bk-banner" data-tone="neg"><span>{job.error}</span></div>}
        {job.output && <details><summary className="ig-muted">apt çıktısının sonu</summary><pre style={{ whiteSpace: "pre-wrap", maxHeight: 200, overflow: "auto", margin: 0 }}>{job.output}</pre></details>}
        {job.state === "running" && <Note>İlerleme yüzdesi yoktur; aşamalar gösterilir. Sayfayı kapatsanız da iş sunucuda sürer.</Note>}
      </div>}
    </>}
  </Card>;
}
