"use client";
import { apiFetch } from "../apiclient";
import { useEffect, useState } from "react";
import { Card } from "../../components/ingot/shell/kit";

const fmtUp = (s) => { const d = Math.floor(s / 86400), h = Math.floor((s % 86400) / 3600), m = Math.floor((s % 3600) / 60); return (d ? d + " gün " : "") + (h ? h + " saat " : "") + m + " dk"; };

// Ayarlar'ın altındaki API belgeleri + sistem bilgisi kartları.
export default function ApiDocsCard({ role }) {
  const client = role === "client";
  const [info, setInfo] = useState(null);
  const [bad, setBad] = useState(false);
  useEffect(() => {
    if (client) return undefined;
    let off = false;
    apiFetch("/api/v1/system", { credentials: "same-origin" }).then((r) => { if (!r.ok) throw new Error(); return r.json(); })
      .then((j) => { if (!off) setInfo(j); }).catch(() => { if (!off) setBad(true); });
    return () => { off = true; };
  }, [client]);
  return <>
    <Card title="API belgeleri" sub="Makine okunur OpenAPI şeması. Kimlik doğrulama için Ayarlar'daki API token'larını kullanın.">
      <a className="ig-link" href="/api/v1/openapi.json" target="_blank" rel="noopener noreferrer">openapi.json</a>
    </Card>
    {!client && <Card title="Sistem bilgisi">
      {bad && <p className="ig-muted">Sistem bilgisi okunamadı.</p>}
      {!bad && !info && <p className="ig-muted">Yükleniyor…</p>}
      {info && <div className="bk-stack">
        <div>Sunucu: <span className="ig-strong">{info.hostname}</span></div>
        <div>İşletim sistemi: <span className="ig-strong">{info.os}/{info.arch}</span> · {info.cpus} çekirdek</div>
        <div>Panel sürümü (Go): <span className="ig-strong">{info.go_version}</span></div>
        <div>Panel çalışma süresi: <span className="ig-strong">{fmtUp(info.panel_uptime_seconds || 0)}</span></div>
      </div>}
    </Card>}
  </>;
}
