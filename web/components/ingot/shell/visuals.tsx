import * as I from "./icons";
import type { ReactNode } from "react";

// Color identifies the job, consistently across navigation, page headers and tools.
export type Accent = "orange" | "blue" | "violet" | "green" | "red" | "cyan" | "amber";
export const PAGE_VISUALS: Record<string, { icon: typeof I.Globe; tone: Accent; section: string }> = {
  home: { icon: I.LayoutDashboard, tone: "orange", section: "Genel" },
  sites: { icon: I.Globe, tone: "orange", section: "Barındırma" },
  site: { icon: I.Globe, tone: "orange", section: "Site yönetimi" },
  newsite: { icon: I.Plus, tone: "orange", section: "Barındırma" },
  apps: { icon: I.Puzzle, tone: "violet", section: "Uygulamalar" },
  app_catalog: { icon: I.Package, tone: "violet", section: "Uygulamalar" },
  sites_overview: { icon: I.LayoutGrid, tone: "orange", section: "Barındırma" },
  wp_toolkit: { icon: I.Layers, tone: "blue", section: "WordPress" },
  dns: { icon: I.Globe, tone: "cyan", section: "Alan adları" },
  domains_ssl: { icon: I.Certificate, tone: "cyan", section: "Alan adları" },
  dns_records: { icon: I.PlugConnected, tone: "cyan", section: "Alan adları" },
  hosts: { icon: I.Target, tone: "cyan", section: "Alan adları" },
  redirects: { icon: I.Route, tone: "cyan", section: "Alan adları" },
  mail: { icon: I.Mail, tone: "blue", section: "İletişim" },
  mail_manager: { icon: I.Inbox, tone: "blue", section: "İletişim" },
  backup: { icon: I.CloudServer, tone: "green", section: "Veri koruma" },
  backup_manager: { icon: I.Calendar, tone: "green", section: "Veri koruma" },
  security: { icon: I.Shield, tone: "red", section: "Güvenlik" },
  firewall: { icon: I.FileShield, tone: "red", section: "Güvenlik" },
  ipblock: { icon: I.Ban, tone: "red", section: "Güvenlik" },
  server: { icon: I.Server, tone: "violet", section: "Altyapı" },
  monitor: { icon: I.ActivityI, tone: "violet", section: "Altyapı" },
  php_all: { icon: I.Hammer, tone: "violet", section: "Çalışma ortamı" },
  cron_all: { icon: I.Clock, tone: "amber", section: "Otomasyon" },
  db_all: { icon: I.Database, tone: "blue", section: "Veri yönetimi" },
  db_tools: { icon: I.Table, tone: "blue", section: "Veri yönetimi" },
  deploy_access: { icon: I.Route, tone: "violet", section: "Dağıtım" },
  files_disk: { icon: I.Reports, tone: "blue", section: "Dosyalar" },
  file_manager: { icon: I.Folder, tone: "blue", section: "Dosyalar" },
  sftp_accounts: { icon: I.Lock, tone: "blue", section: "Dosyalar" },
  uptime: { icon: I.Support, tone: "green", section: "İzleme" },
  site_traffic: { icon: I.ChartBar, tone: "cyan", section: "İzleme" },
  audit: { icon: I.FileText, tone: "violet", section: "İzleme" },
  logs_all: { icon: I.Book, tone: "violet", section: "İzleme" },
  notifications: { icon: I.Bell, tone: "amber", section: "Hesap" },
  users: { icon: I.Users, tone: "violet", section: "Erişim yönetimi" },
  user_access: { icon: I.Eye, tone: "violet", section: "Erişim yönetimi" },
  resellers: { icon: I.Briefcase, tone: "violet", section: "Erişim yönetimi" },
  api_tokens: { icon: I.Key, tone: "amber", section: "Geliştirici" },
  assistant: { icon: I.Robot, tone: "violet", section: "Asistan" },
  settings: { icon: I.Settings, tone: "violet", section: "Hesap" },
  my_sessions: { icon: I.Bolt, tone: "violet", section: "Hesap" },
};

export function subjectVisual(title: ReactNode) {
  const t = typeof title === "string" ? title.toLocaleLowerCase("tr-TR") : "";
  if (/php|sürüm|çalışma süresi|runtime/.test(t)) return { icon: I.Hammer, tone: "violet" as Accent };
  if (/yedek|geri yükle|saklama/.test(t)) return { icon: I.CloudServer, tone: "green" as Accent };
  if (/güven|zararlı|koruma|karantina|ip engel|firewall/.test(t)) return { icon: I.Shield, tone: "red" as Accent };
  if (/veritaban|tablo|sql|mariadb|adminer/.test(t)) return { icon: I.Database, tone: "blue" as Accent };
  if (/dosya|klasör|sftp|ftp|disk|çöp/.test(t)) return { icon: I.Folder, tone: "blue" as Accent };
  if (/mail|posta|kutu/.test(t)) return { icon: I.Mail, tone: "blue" as Accent };
  if (/dns|alan ad|sertifika|ssl|adres|yönlendir/.test(t)) return { icon: I.Globe, tone: "cyan" as Accent };
  if (/görev|cron|zamanla/.test(t)) return { icon: I.Clock, tone: "amber" as Accent };
  if (/kullanıcı|hesap|bayi|müşteri|oturum|erişim/.test(t)) return { icon: I.Users, tone: "violet" as Accent };
  if (/anahtar|api|token/.test(t)) return { icon: I.Key, tone: "amber" as Accent };
  if (/günlük|denetim|işlem/.test(t)) return { icon: I.FileText, tone: "violet" as Accent };
  if (/wordpress|eklenti|tema/.test(t)) return { icon: I.Layers, tone: "blue" as Accent };
  if (/uygulama|katalog|git|yayın|klon/.test(t)) return { icon: I.Package, tone: "violet" as Accent };
  if (/bildirim|olay|sessiz/.test(t)) return { icon: I.Bell, tone: "amber" as Accent };
  if (/kaynak|bellek|işlemci|izleme|trafik|durum|sunucu|sağlık/.test(t)) return { icon: I.ActivityI, tone: "violet" as Accent };
  return { icon: I.LayoutGrid, tone: "orange" as Accent };
}

export function actionIcon(label: string) {
  const t = label.toLocaleLowerCase("tr-TR");
  if (/sil|kaldır|temizle/.test(t)) return I.Trash;
  if (/yenile|güncelle|yeniden dene|tara/.test(t)) return I.Refresh;
  if (/kaydet|uygula|tamam|onayla/.test(t)) return I.Check;
  if (/vazgeç|iptal|kapat|gizle/.test(t)) return I.X;
  if (/yeni|ekle|oluştur|kur/.test(t)) return I.Plus;
  if (/indir|yedek|içe aktar|taşı/.test(t)) return I.Download;
  if (/geri|önceki/.test(t)) return I.ChevronsLeft;
  if (/devam|sonraki|aç|yönet|ayarla|ayrıntı|düzenle|değiştir/.test(t)) return I.ChevronRight;
  if (/göster|görüntüle/.test(t)) return I.Eye;
  if (/giriş|gir|bağlan/.test(t)) return I.Logout;
  return undefined;
}
