// Ekran kayıt defteri. Yeni bir ekran eklemek için page.js'e dokunmadan buraya kayıt ekleyin:
//   key: { label: "Etiket", icon: I.Icon, group: "Menü grubu", keywords: "Ctrl/Cmd+K aramasında eşleşen ek sözcükler", roles: ["admin","viewer","client"], after: "sites" (isteğe bağlı), Component }
// Component şu özellikleri alır: ui, api, sites, me, h, busy, run.
import { Icons as I } from "../../components/ingot/shell/kit";
import SitesOverview from "./sites_overview";
import CronAll from "./cron_all";
import PhpAll from "./php_all";
import DbAll from "./db_all";
import DeployAccess from "./deploy_access";
import LogsAll from "./logs_all";
import FilesDisk from "./files_disk";
import DomainsSsl from "./domains_ssl";
import AuditLog from "./audit_log";
import UserAccess from "./user_access";
import MySessions from "./my_sessions";
import Notifications from "./notifications";
import DnsRecords from "./dns_records";
import ApiTokens from "./api_tokens";

export const SCREENS = {
  sites_overview: { label: "Site özeti", icon: I.LayoutGrid, group: "Web", keywords: "özet toplu durum tüm siteler toplu işlem askıya al", roles: ["viewer", "client"], after: "sites", Component: SitesOverview },
  cron_all: { label: "Zamanlı görevler", icon: I.Clock, group: "Araçlar", keywords: "cron zamanlı görev zamanlanmış wp-cron", roles: ["viewer", "client"], after: "sites_overview", Component: CronAll },
  php_all: { label: "PHP yöneticisi", icon: I.Hammer, group: "Araçlar", keywords: "php sürüm bellek memory_limit upload wordpress", roles: ["viewer", "client"], after: "cron_all", Component: PhpAll },
  db_all: { label: "Veritabanları", icon: I.Database, group: "Araçlar", keywords: "veritabanı database mysql adminer db tablo", roles: ["viewer", "client"], after: "php_all", Component: DbAll },
  deploy_access: { label: "SFTP ve Git dağıtımı", icon: I.Route, group: "Araçlar", keywords: "sftp ssh git deploy webhook dağıtım yayın", roles: ["viewer", "client"], after: "db_all", Component: DeployAccess },
  files_disk: { label: "Dosyalar ve disk kullanımı", icon: I.Reports, group: "Araçlar", keywords: "dosya disk kullanım boyut dosya yöneticisi kota", roles: ["viewer"], after: "deploy_access", Component: FilesDisk },
  domains_ssl: { label: "Alan adları ve SSL", icon: I.Certificate, group: "Web", keywords: "ssl sertifika https letsencrypt takma ad alias yönlendirme domain alan adı", roles: ["viewer", "client"], after: "dns", Component: DomainsSsl },
  dns_records: { label: "DNS kayıt düzenleyici", icon: I.PlugConnected, group: "Web", keywords: "dns cloudflare kayıt düzenle toplu ekle a kaydı mx txt cname sunucuya yönlen ip alan adı", roles: ["viewer"], after: "domains_ssl", Component: DnsRecords },
  audit: { label: "Denetim kaydı", icon: I.FileText, group: "Sunucu", keywords: "denetim kayıt log işlem geçmişi ip csv dışa aktar süzgeç kullanıcı tarih", roles: ["viewer"], after: "monitor", Component: AuditLog },
  user_access: { label: "Kullanıcı erişimi", icon: I.Eye, group: "Hesap", keywords: "kullanıcı hesap askıya al etkinleştir parola e-posta rol oturum oturumlar giriş geçmişi ip başarısız deneme", roles: [], after: "users", Component: UserAccess },
  api_tokens: { label: "API anahtarları", icon: I.Key, group: "Hesap", keywords: "api anahtarı token mcp ajan claude izin matrisi son kullanma süre ip kısıtı cidr salt okunur özel site kısıtı iptal", roles: [], after: "user_access", Component: ApiTokens },
  my_sessions: { label: "Oturumlarım", icon: I.Bolt, group: "Hesap", keywords: "oturum oturumlar giriş geçmişi cihaz çıkış ip", roles: ["viewer", "client"], after: "settings", Component: MySessions },
  logs_all: { label: "Günlükler", icon: I.Book, group: "Sunucu", keywords: "günlük log erişim hata uygulama access error debug", roles: ["viewer", "client"], after: "audit", Component: LogsAll },
  notifications: { label: "Bildirimler", icon: I.Bell, group: "Sunucu", keywords: "bildirim zil uyarı olay webhook e-posta mail sessiz saat site down ssl süre disk dolu yedek hatası güvenlik taraması giriş başarısız okundu", roles: ["viewer"], after: "logs_all", Component: Notifications },
};
