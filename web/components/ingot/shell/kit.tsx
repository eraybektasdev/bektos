"use client";
/**
 * Ingot UI shell kit: the app shell of a dashboard (icon rail, sidebar, topbar with breadcrumb, ⌘K search,
 * notifications and account menu) plus the working primitives every page is built from: PageHeader, Card, KpiCard,
 * DataTable (tabs, search, sort, pagination, row menus), Tabs, Dropdown, Switch, Pill, Modal, Drawer, toasts.
 * Every colour comes from theme.css (the system's --ig-* tokens). Served by the Ingot UI MCP (scaffold_screen).
 */
import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import * as I from "./icons";

export { I as Icons };
export type IconC = (p: { size?: number; style?: React.CSSProperties; className?: string }) => ReactNode;
export type NavItem = { id: string; label: string; icon: IconC; badge?: number; group?: string };
export type Command = { id: string; label: string; icon?: IconC; run: () => void };
export type Notice = { id: string | number; title: string; body: string; time: string; tone?: "pos" | "neg" | "warn" | "info" };
export type Tone = "pos" | "neg" | "warn" | "info" | "neutral";

/* ---------- small hooks ---------- */

/** Closes a popover on outside click or Escape. */
export function useDismiss(open: boolean, close: () => void) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const down = (e: MouseEvent) => { if (ref.current && !ref.current.contains(e.target as Node)) close(); };
    const key = (e: KeyboardEvent) => { if (e.key === "Escape") close(); };
    document.addEventListener("mousedown", down);
    document.addEventListener("keydown", key);
    return () => { document.removeEventListener("mousedown", down); document.removeEventListener("keydown", key); };
  }, [open, close]);
  return ref;
}
function useEscape(fn: () => void) {
  useEffect(() => { const k = (e: KeyboardEvent) => e.key === "Escape" && fn(); window.addEventListener("keydown", k); return () => window.removeEventListener("keydown", k); }, [fn]);
}

const ToastCtx = createContext<(msg: string) => void>(() => {});
/** Show a short confirmation, e.g. toast("Agent created"). */
export const useToast = () => useContext(ToastCtx);

/* ---------- shell ---------- */

export interface AppShellProps {
  brand: string;
  layout: "frame" | "panel" | "flat";
  rail?: boolean;
  nav: NavItem[];
  /** Pinned to the bottom of the sidebar, e.g. Settings. */
  footer?: NavItem[];
  page: string;
  onNavigate: (id: string) => void;
  user: { name: string; email: string; initials: string };
  notifications?: Notice[];
  /** Extra ⌘K actions (pages and nav are added for you). */
  commands?: Command[];
  workspace?: string;
  onSignOut?: () => void;
  children: ReactNode;
}

export function AppShell({ brand, layout, rail, nav, footer = [], page, onNavigate, user, notifications = [], commands = [], workspace = "bektOS", onSignOut, children }: AppShellProps) {
  const [collapsed, setCollapsed] = useState(false);
  const [palette, setPalette] = useState(false);
  const [toast, setToast] = useState<string | null>(null);
  useEffect(() => { if (!toast) return; const t = setTimeout(() => setToast(null), 2600); return () => clearTimeout(t); }, [toast]);
  useEffect(() => {
    const k = (e: KeyboardEvent) => { if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") { e.preventDefault(); setPalette((p) => !p); } };
    window.addEventListener("keydown", k);
    return () => window.removeEventListener("keydown", k);
  }, []);
  const all = [...nav, ...footer];
  const current = all.find((n) => n.id === page);
  const groups = nav.reduce<Record<string, NavItem[]>>((g, n) => ((g[n.group ?? "Main"] ??= []).push(n), g), {});
  const NavBtn = ({ n }: { n: NavItem }) => (
    <button className="ig-nav" aria-current={n.id === page ? "page" : undefined} title={collapsed ? n.label : undefined} onClick={() => onNavigate(n.id)}>
      <n.icon size={16} />
      <span className="ig-hide-c">{n.label}</span>
      {n.badge !== undefined && <span className="ig-badge ig-hide-c">{n.badge}</span>}
    </button>
  );
  return (
    <ToastCtx.Provider value={setToast}>
      <div className="ig-app" data-layout={layout}>
        {rail && layout === "frame" && (
          <aside className="ig-rail" aria-label="Quick navigation">
            <span className="ig-rail-logo" aria-hidden><I.LayoutGrid size={15} /></span>
            {nav.map((n) => (
              <button key={n.id} className="ig-rail-btn" data-on={n.id === page} aria-label={n.label} title={n.label} onClick={() => onNavigate(n.id)}>
                <n.icon size={18} />
              </button>
            ))}
          </aside>
        )}
        <div className="ig-frame">
          <nav className="ig-sidebar" data-collapsed={collapsed} aria-label="Main">
            <div className="ig-sb-head">
              <span className="ig-brand ig-hide-c"><span className="ig-brand-mark" aria-hidden>{brand.slice(0, 1)}</span>{brand}</span>
              <button className="ig-sq" aria-label={collapsed ? "Menüyü aç" : "Menüyü daralt"} onClick={() => setCollapsed((c) => !c)}>
                {collapsed ? <I.ChevronsRight size={16} /> : <I.ChevronsLeft size={16} />}
              </button>
            </div>
            {Object.entries(groups).map(([g, items]) => (
              <div className="ig-sb-group" key={g}>
                <p className="ig-sb-label ig-hide-c">{g}</p>
                {items.map((n) => <NavBtn key={n.id} n={n} />)}
              </div>
            ))}
            {footer.length > 0 && <div className="ig-sb-foot">{footer.map((n) => <NavBtn key={n.id} n={n} />)}</div>}
          </nav>
          <div className="ig-main">
            <Topbar workspace={workspace} title={current?.label ?? ""} user={user} notifications={notifications} onSearch={() => setPalette(true)} onNavigate={onNavigate} onSignOut={onSignOut} hasSettings={all.some((n) => n.id === "settings")} />
            <div className="ig-mobile-nav" role="tablist" aria-label="Pages">
              {all.map((n) => <button key={n.id} role="tab" aria-selected={n.id === page} className="ig-tab" onClick={() => onNavigate(n.id)}>{n.label}</button>)}
            </div>
            <main className="ig-content">{children}</main>
          </div>
        </div>
        {palette && (
          <Palette onClose={() => setPalette(false)} items={[
            ...all.map((n) => ({ id: "go-" + n.id, label: n.label + " sayfasına git", icon: n.icon, run: () => onNavigate(n.id) })),
            ...commands,
          ]} />
        )}
        {toast && <div className="ig-toast" role="status"><I.Check size={15} /> {toast}</div>}
      </div>
    </ToastCtx.Provider>
  );
}

function Topbar({ workspace, title, user, notifications, onSearch, onNavigate, onSignOut, hasSettings }: { onSignOut?: () => void; workspace: string; title: string; user: AppShellProps["user"]; notifications: Notice[]; onSearch: () => void; onNavigate: (id: string) => void; hasSettings: boolean }) {
  const toast = useToast();
  const [bell, setBell] = useState(false);
  const [me, setMe] = useState(false);
  const [unread, setUnread] = useState(notifications.length);
  const closeBell = useCallback(() => setBell(false), []);
  const closeMe = useCallback(() => setMe(false), []);
  const bellRef = useDismiss(bell, closeBell);
  const meRef = useDismiss(me, closeMe);
  return (
    <header className="ig-topbar">
      <div style={{ display: "flex", alignItems: "center", gap: 13, minWidth: 0 }}>
        <div className="ig-crumbs"><I.LayoutGrid size={14} /><span>{workspace}</span><I.ChevronRight size={14} /><span className="ig-crumb-now">{title}</span></div>
        <button className="ig-search" onClick={onSearch} aria-label="Ara (Ctrl K)"><I.Search size={16} />Ara…<span className="ig-kbd">⌘ K</span></button>
      </div>
      <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
        <div ref={bellRef} style={{ position: "relative" }}>
          <button className="ig-icon-btn" aria-label={"Notifications, " + unread + " unread"} aria-expanded={bell} onClick={() => setBell((b) => !b)}>
            <I.Bell size={16} />
            {unread > 0 && <span className="ig-count">{unread}</span>}
          </button>
          {bell && (
            <div className="ig-pop" style={{ top: 40, right: 0, width: 340 }}>
              <div className="ig-pop-head">Bildirimler<button className="ig-ghost" style={{ height: 24 }} disabled={!unread} onClick={() => { setUnread(0); toast("Tamam"); }}>Hepsini okundu say</button></div>
              {notifications.length === 0 && <p className="ig-empty">Yeni bildirim yok.</p>}
              {notifications.map((n, i) => (
                <div key={n.id} style={{ display: "flex", gap: 10, padding: 10, borderRadius: 8, background: i < unread ? "var(--ig-hover)" : "transparent" }}>
                  <Pill tone={n.tone ?? "info"} style={{ width: 26, height: 26, padding: 0, justifyContent: "center", flexShrink: 0 }}>{n.tone === "neg" ? <I.X size={13} /> : n.tone === "warn" ? <I.Pause size={13} /> : <I.Bell size={13} />}</Pill>
                  <div>
                    <p style={{ margin: 0, fontSize: 13, fontWeight: 500, color: "var(--ig-ink)" }}>{n.title}</p>
                    <p style={{ margin: "2px 0 0", fontSize: 12, color: "var(--ig-muted)" }}>{n.body}</p>
                    <p style={{ margin: "4px 0 0", fontSize: 11, color: "var(--ig-faint)" }}>{n.time}</p>
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
        <div ref={meRef} style={{ position: "relative" }}>
          <button className="ig-icon-btn" style={{ padding: 0 }} aria-label="Account menu" aria-expanded={me} onClick={() => setMe((m) => !m)}><span className="ig-avatar">{user.initials}</span></button>
          {me && (
            <div className="ig-pop" style={{ top: 40, right: 0, minWidth: 220 }}>
              <div style={{ padding: "8px 10px" }}><p style={{ margin: 0, fontWeight: 500, color: "var(--ig-ink)" }}>{user.name}</p><p style={{ margin: "2px 0 0", fontSize: 12, color: "var(--ig-muted)" }}>{user.email}</p></div>
              <div className="ig-pop-sep" />
              {hasSettings && <button className="ig-pop-item" onClick={() => { setMe(false); onNavigate("settings"); }}><I.Settings size={16} /> Ayarlar</button>}
              <button className="ig-pop-item ig-danger" onClick={() => { setMe(false); onSignOut?.(); }}><I.Logout size={16} /> Çıkış yap</button>
            </div>
          )}
        </div>
      </div>
    </header>
  );
}

function Palette({ items, onClose }: { items: Command[]; onClose: () => void }) {
  const [q, setQ] = useState("");
  const [i, setI] = useState(0);
  const list = items.filter((x) => x.label.toLowerCase().includes(q.toLowerCase()));
  useEffect(() => setI(0), [q]);
  const pick = (n: number) => { const it = list[n]; if (!it) return; onClose(); it.run(); };
  return (
    <div className="ig-overlay" onMouseDown={(e) => e.target === e.currentTarget && onClose()}>
      <div className="ig-palette" role="dialog" aria-modal="true" aria-label="Komut menüsü">
        <input autoFocus value={q} onChange={(e) => setQ(e.target.value)} placeholder="Sayfa ve işlem ara…" aria-label="Search"
          onKeyDown={(e) => { if (e.key === "Escape") onClose(); if (e.key === "ArrowDown") { e.preventDefault(); setI((x) => Math.min(list.length - 1, x + 1)); } if (e.key === "ArrowUp") { e.preventDefault(); setI((x) => Math.max(0, x - 1)); } if (e.key === "Enter") pick(i); }} />
        <div style={{ padding: 6, maxHeight: 340, overflow: "auto" }}>
          {list.map((it, n) => { const Ic = it.icon ?? I.ChevronRight; return <button key={it.id} className="ig-pop-item" data-active={n === i} onMouseEnter={() => setI(n)} onClick={() => pick(n)}><Ic size={16} />{it.label}</button>; })}
          {!list.length && <p className="ig-empty">Sonuç yok.</p>}
        </div>
      </div>
    </div>
  );
}

/* ---------- page primitives ---------- */

export function PageHeader({ title, sub, actions }: { title: string; sub?: ReactNode; actions?: ReactNode }) {
  return (
    <div className="ig-head">
      <div><h1 className="ig-title">{title}</h1>{sub && <p className="ig-sub">{sub}</p>}</div>
      {actions && <div className="ig-actions">{actions}</div>}
    </div>
  );
}

export function Card({ title, sub, action, children, style }: { title?: ReactNode; sub?: ReactNode; action?: ReactNode; children: ReactNode; style?: React.CSSProperties }) {
  return (
    <section className="ig-card" style={style} aria-label={typeof title === "string" ? title : undefined}>
      {(title || action) && <div className="ig-card-head"><div>{title && <h2 className="ig-card-title">{title}</h2>}{sub && <p className="ig-card-sub">{sub}</p>}</div>{action}</div>}
      {children}
    </section>
  );
}

/** KPI card: label + icon, value, change vs the period, then three breakdown rows (the layout every system template uses). */
export function KpiCard({ icon: Ic, label, value, unit, delta, good = "up", compare, rows }: { icon: IconC; label: string; value: string; unit?: string; delta: string; good?: "up" | "down"; compare: string; rows: { icon?: IconC; label: string; value: ReactNode }[] }) {
  const up = !delta.trim().startsWith("-") && !delta.trim().startsWith("−");
  const positive = good === "up" ? up : !up;
  return (
    <div className="ig-card">
      <div className="ig-kpi-label"><Ic size={16} />{label}</div>
      <div className="ig-kpi-value">{value}{unit && <small> {unit}</small>}</div>
      <div className="ig-kpi-delta"><span className={positive ? "ig-up" : "ig-down"}><I.ArrowUp size={13} style={{ transform: up ? undefined : "rotate(180deg)" }} />{delta}</span>{compare}</div>
      <div className="ig-kpi-rows">
        {rows.map((r) => { const R = r.icon; return <div className="ig-kpi-row" key={r.label}><span>{R && <R size={14} />}{r.label}</span><span>{r.value}</span></div>; })}
      </div>
    </div>
  );
}

export function Pill({ tone = "neutral", children, style }: { tone?: Tone; children: ReactNode; style?: React.CSSProperties }) {
  return <span className="ig-pill" data-tone={tone} style={style}>{children}</span>;
}

export function Tabs<T extends string>({ value, onChange, items, label }: { value: T; onChange: (v: T) => void; items: { id: T; label: string; count?: number }[]; label: string }) {
  return (
    <div className="ig-tabs" role="tablist" aria-label={label}>
      {items.map((t) => <button key={t.id} role="tab" aria-selected={t.id === value} className="ig-tab" onClick={() => onChange(t.id)}>{t.label}{t.count !== undefined && <span className="ig-n">{t.count}</span>}</button>)}
    </div>
  );
}

export function Dropdown<T extends string>({ value, options, onChange, icon: Ic, label }: { value: T; options: { id: T; label: string }[]; onChange: (v: T) => void; icon?: IconC; label: string }) {
  const [open, setOpen] = useState(false);
  const close = useCallback(() => setOpen(false), []);
  const ref = useDismiss(open, close);
  return (
    <div ref={ref} style={{ position: "relative" }}>
      <button className="ig-btn" aria-haspopup="listbox" aria-expanded={open} aria-label={label} onClick={() => setOpen((o) => !o)}>
        {Ic && <Ic size={16} />}{options.find((o) => o.id === value)?.label}<I.ChevronDown size={14} />
      </button>
      {open && (
        <div className="ig-pop" role="listbox" style={{ top: 40, right: 0 }}>
          {options.map((o) => <button key={o.id} role="option" aria-selected={o.id === value} className="ig-pop-item" onClick={() => { onChange(o.id); setOpen(false); }}><span style={{ flex: 1 }}>{o.label}</span>{o.id === value && <I.Check size={15} />}</button>)}
        </div>
      )}
    </div>
  );
}

export function Switch({ on, onChange, label }: { on: boolean; onChange: (v: boolean) => void; label: string }) {
  return <button role="switch" aria-checked={on} aria-label={label} className="ig-switch" onClick={() => onChange(!on)} />;
}

export type RowAction = { label: string; icon: IconC; onClick: () => void; danger?: boolean; hidden?: boolean };
export function RowMenu({ items }: { items: RowAction[] }) {
  const [open, setOpen] = useState(false);
  const close = useCallback(() => setOpen(false), []);
  const ref = useDismiss(open, close);
  return (
    <div ref={ref} style={{ position: "relative", display: "inline-block" }}>
      <button className="ig-ghost" aria-label="Diğer işlemler" aria-expanded={open} onClick={() => setOpen((o) => !o)}><I.Dots size={16} /></button>
      {open && (
        <div className="ig-pop" style={{ top: 32, right: 0, minWidth: 170 }}>
          {items.filter((x) => !x.hidden).map((x) => <button key={x.label} className={"ig-pop-item" + (x.danger ? " ig-danger" : "")} onClick={() => { setOpen(false); x.onClick(); }}><x.icon size={15} />{x.label}</button>)}
        </div>
      )}
    </div>
  );
}

export function SearchInput({ value, onChange, placeholder }: { value: string; onChange: (v: string) => void; placeholder: string }) {
  return <label className="ig-mini-search"><I.Search size={14} /><input value={value} onChange={(e) => onChange(e.target.value)} placeholder={placeholder} aria-label={placeholder} /></label>;
}

export type Column<T> = { key: string; label: string; render: (row: T) => ReactNode; sort?: (row: T) => string | number; width?: number };
/**
 * Data table with everything wired: optional status tabs (counts included), search, a sortable column, pagination,
 * a row menu and row click. Keep pageSize at 5 for a small table on an overview.
 */
export function DataTable<T extends { id: string }>({ title, rows, columns, tabs, searchText, pageSize = 8, actions, onRowClick, empty = "Henüz bir şey yok.", toolbar }: {
  title?: string; rows: T[]; columns: Column<T>[]; tabs?: { label: string; value: (row: T) => string; options: string[] }; searchText?: (row: T) => string;
  pageSize?: number; actions?: (row: T) => RowAction[]; onRowClick?: (row: T) => void; empty?: string; toolbar?: ReactNode;
}) {
  const [tab, setTab] = useState("Tümü");
  const [q, setQ] = useState("");
  const sortable = columns.find((c) => c.sort);
  const [sortKey, setSortKey] = useState<string | null>(null);
  const [asc, setAsc] = useState(true);
  const [p, setP] = useState(0);
  const view = useMemo(() => {
    let r = rows.filter((x) => (!tabs || tab === "Tümü" || tabs.value(x) === tab) && (!searchText || searchText(x).toLowerCase().includes(q.toLowerCase())));
    const c = columns.find((x) => x.key === sortKey);
    if (c?.sort) r = [...r].sort((a, b) => { const A = c.sort!(a), B = c.sort!(b); return (A > B ? 1 : A < B ? -1 : 0) * (asc ? 1 : -1); });
    return r;
  }, [rows, tab, q, sortKey, asc, columns, tabs, searchText]);
  useEffect(() => setP(0), [tab, q]);
  const pages = Math.max(1, Math.ceil(view.length / pageSize));
  const shown = view.slice(p * pageSize, p * pageSize + pageSize);
  return (
    <section aria-label={title}>
      {(title || tabs || searchText || toolbar) && (
        <div className="ig-card-head" style={{ marginBottom: 10 }}>
          <div style={{ display: "flex", alignItems: "center", gap: 12, flexWrap: "wrap" }}>
            {title && <h2 className="ig-card-title">{title}</h2>}
            {tabs && <Tabs label="Filtre" value={tab} onChange={setTab} items={["Tümü", ...tabs.options].map((o) => ({ id: o, label: o, count: o === "Tümü" ? rows.length : rows.filter((r) => tabs.value(r) === o).length }))} />}
          </div>
          <div className="ig-actions">{toolbar}{searchText && <SearchInput value={q} onChange={setQ} placeholder={"Ara…"} />}</div>
        </div>
      )}
      <div className="ig-table-wrap">
        <div className="ig-table-scroll">
          <table className="ig-table">
            <thead>
              <tr>
                {columns.map((c) => (
                  <th key={c.key} style={c.width ? { width: c.width } : undefined}>
                    {c.sort ? <button className="ig-sort" onClick={() => { if (sortKey === c.key) setAsc((a) => !a); else { setSortKey(c.key); setAsc(true); } }}>{c.label}<I.ChevronDown size={12} style={{ transform: sortKey === c.key && !asc ? "rotate(180deg)" : undefined, opacity: sortKey === c.key ? 1 : 0.5 }} /></button> : c.label}
                  </th>
                ))}
                {actions && <th style={{ width: 44 }} />}
              </tr>
            </thead>
            <tbody>
              {shown.map((r) => (
                <tr key={r.id} onClick={onRowClick ? (e) => { if (!(e.target as HTMLElement).closest("button,a,input")) onRowClick(r); } : undefined} style={onRowClick ? { cursor: "pointer" } : undefined}>
                  {columns.map((c) => <td key={c.key}>{c.render(r)}</td>)}
                  {actions && <td><RowMenu items={actions(r)} /></td>}
                </tr>
              ))}
              {!shown.length && <tr><td colSpan={columns.length + (actions ? 1 : 0)} className="ig-empty">{empty}</td></tr>}
            </tbody>
          </table>
        </div>
        <div className="ig-table-foot">
          <span>Gösterilen {view.length ? p * pageSize + 1 : 0}–{Math.min(view.length, p * pageSize + pageSize)} / {view.length}</span>
          <span style={{ display: "flex", gap: 6 }}>
            <button className="ig-btn" style={{ height: 30 }} disabled={p === 0} onClick={() => setP((n) => n - 1)}>Önceki</button>
            <button className="ig-btn" style={{ height: 30 }} disabled={p >= pages - 1} onClick={() => setP((n) => n + 1)}>Sonraki</button>
          </span>
        </div>
      </div>
      {sortable ? null : null}
    </section>
  );
}

export function Modal({ title, onClose, children, footer }: { title: string; onClose: () => void; children: ReactNode; footer: ReactNode }) {
  useEscape(onClose);
  return (
    <div className="ig-overlay" onMouseDown={(e) => e.target === e.currentTarget && onClose()}>
      <div className="ig-modal" role="dialog" aria-modal="true" aria-label={title}>
        <div className="ig-modal-head"><h2 className="ig-card-title">{title}</h2><button className="ig-sq" aria-label="Kapat" onClick={onClose}><I.X size={15} /></button></div>
        <div className="ig-modal-body">{children}</div>
        <div className="ig-modal-foot">{footer}</div>
      </div>
    </div>
  );
}

export function Drawer({ title, sub, onClose, children, footer }: { title: ReactNode; sub?: ReactNode; onClose: () => void; children: ReactNode; footer?: ReactNode }) {
  useEscape(onClose);
  return (
    <>
      <div className="ig-overlay" style={{ background: "rgba(17,17,17,.18)" }} onMouseDown={onClose} />
      <aside className="ig-drawer" role="dialog" aria-modal="true">
        <div className="ig-modal-head" style={{ padding: "18px 18px 12px", boxShadow: "inset 0 -1px 0 var(--ig-line-soft)" }}><div><h2 className="ig-card-title">{title}</h2>{sub && <p className="ig-card-sub">{sub}</p>}</div><button className="ig-sq" aria-label="Kapat" onClick={onClose}><I.X size={15} /></button></div>
        <div style={{ padding: 18, display: "flex", flexDirection: "column", gap: 14, overflow: "auto", flex: 1 }}>{children}</div>
        {footer && <div className="ig-modal-foot">{footer}</div>}
      </aside>
    </>
  );
}

export const FieldRow = ({ label, value }: { label: string; value: ReactNode }) => <div className="ig-field-row"><span className="ig-muted">{label}</span><span style={{ color: "var(--ig-ink)" }}>{value}</span></div>;

/**
 * Fits a fixed-size Ingot library component (they keep their Figma size) to the column it sits in, scaling it down
 * when the column is narrower. Library cards bring their own frame, so don't also wrap them in <Card>.
 */
export function Fit({ children }: { children: ReactNode }) {
  const outer = useRef<HTMLDivElement>(null);
  const inner = useRef<HTMLDivElement>(null);
  const [box, setBox] = useState({ k: 1, h: 0 });
  useEffect(() => {
    const o = outer.current, i = inner.current;
    if (!o || !i) return;
    const measure = () => {
      const w = i.scrollWidth, h = i.scrollHeight;
      const k = w ? Math.min(1, o.clientWidth / w) : 1;
      setBox((b) => (Math.abs(b.k - k) > 0.001 || b.h !== h * k ? { k, h: h * k } : b));
    };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(o);
    ro.observe(i);
    return () => ro.disconnect();
  }, []);
  return (
    <div ref={outer} style={{ width: "100%", height: box.h || undefined, overflow: "hidden" }}>
      <div ref={inner} style={{ width: "max-content", transform: `scale(${box.k})`, transformOrigin: "0 0" }}>{children}</div>
    </div>
  );
}
