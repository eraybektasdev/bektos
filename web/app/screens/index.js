// Ekran kayıt defteri. Yeni bir ekran eklemek için page.js'e dokunmadan buraya kayıt ekleyin:
//   (isteğe bağlı) roleLabels: { reseller: "Başka etiket" } rol başına menü etiketi; rawRole: true ekrana "müşteri gibi" değil gerçek rolü verir.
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
import BackupManager from "./backup_manager";
import Redirects from "./redirects";
import Hosts from "./hosts";
import IpBlock from "./ipblock";
import DbTools from "./db_tools";
import WpToolkit from "./wp_toolkit";
import FileManager from "./file_manager";
import SftpAccounts from "./sftp_accounts";
import Uptime from "./uptime";
import SiteTraffic from "./site_traffic";
import MailManager from "./mail_manager";
import AppCatalog from "./app_catalog";
import Resellers from "./resellers";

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
  backup_manager: { label: "Yedek yöneticisi", icon: I.Calendar, group: "Web", keywords: "yedek zamanlama zamanlayıcı saatlik günlük haftalık saklama sayısı yalnız dosya yalnız veritabanı tekil dosya klasör geri yükle indir arşiv gezgin", roles: ["viewer", "client"], after: "backup", Component: BackupManager },
  redirects: { label: "Yönlendirmeler ve bakım", icon: I.Pause, group: "Web", keywords: "yönlendirme yönlendir redirect 301 302 kalıcı geçici eski adres yeni adres özel hata sayfası 404 403 500 502 503 bakım modu bakım sayfası maintenance retry-after", roles: ["viewer", "client"], after: "dns_records", Component: Redirects },
  ipblock: { label: "IP engeli ve hotlink", icon: I.Ban, group: "Güvenlik", keywords: "ip engelle engel kara liste izin listesi beyaz liste cidr aralık yasakla saldırgan 403 hotlink hotlinking resim çalma bant genişliği referer yalnız izinli ip wp-admin kısıt", roles: ["viewer", "client"], after: "firewall", Component: IpBlock },
  db_tools: { label: "Veritabanı araçları", icon: I.Table, group: "Araçlar", keywords: "veritabanı db sql döküm dump yedek indir yükle içe aktar import export tablo bakım optimize onar repair check analiz mariadb mysql kullanıcı yetki matrisi grant uzaktan erişim remote izin listesi ip 3306", roles: ["viewer", "client"], after: "db_all", Component: DbTools },
  wp_toolkit: { label: "WordPress Toolkit", icon: I.Layers, group: "Web", keywords: "wordpress wp toolkit otomatik güncelleme politikası küçük sürüm çekirdek eklenti tema ara kur wordpress.org kullanıcı parola sıfırla rol yönetici arama değiştir search replace serialize staging test sitesi adres değiştir", roles: ["viewer", "client"], after: "sites_overview", Component: WpToolkit },
  hosts: { label: "Alt alan adları ve takma adlar", icon: I.Target, group: "Web", keywords: "alt alan adı subdomain park alan adı takma ad alias ek alan adı addon belge kökü document root docroot klasör yeni alan adı ekle dns cloudflare ssl sertifika caddy", roles: ["viewer", "client"], after: "redirects", Component: Hosts },
  file_manager: { label: "Dosya yöneticisi", icon: I.Folder, group: "Araçlar", keywords: "dosya yöneticisi gezgin klasör yükle indir düzenle zip aç sıkıştır arşiv unzip chmod izin yetki çöp kutusu geri yükle sil node next uygulama", roles: ["viewer", "client"], after: "files_disk", Component: FileManager },
  uptime: { label: "Çalışma süresi", icon: I.Support, group: "Sunucu", keywords: "uptime çalışma süresi erişilebilirlik kesinti downtime yanıt süresi ping yüzde sla site açık kapalı", roles: ["viewer", "client"], after: "monitor", Component: Uptime },
  site_traffic: { label: "Site trafiği", icon: I.ChartBar, group: "Sunucu", keywords: "trafik istek sayısı ziyaret bant genişliği bandwidth bayt durum kodu 2xx 3xx 4xx 5xx 404 hata en çok istenen yol sayfa günlük istatistik erişim günlüğü access log analitik", roles: ["viewer", "client"], after: "uptime", Component: SiteTraffic },
  mail_manager: { label: "E-posta yönetimi", icon: I.Inbox, group: "Web", keywords: "e-posta eposta mail posta kutusu kota kullanım disk yönlendirme forwarder yönlendir otomatik yanıt autoresponder tatil ofis dışında parola sıfırla spf dkim dmarc mx ptr ters dns teslim spam", roles: ["viewer"], after: "mail", Component: MailManager },
  sftp_accounts: { label: "SFTP hesapları", icon: I.Lock, group: "Araçlar", keywords: "sftp hesap ek hesap klasöre kilitli chroot salt okunur kota anahtar parola ssh tasarımcı müşteri ftp", roles: ["viewer", "client"], after: "deploy_access", Component: SftpAccounts },
  resellers: { label: "Bayiler", roleLabels: { reseller: "Müşterilerim" }, rawRole: true, icon: I.Briefcase, group: "Hesap", keywords: "bayi reseller müşteri kota site sayısı disk trafik beyaz etiket marka panel adı logo alt hesap müşterilerim", roles: ["reseller"], after: "user_access", Component: Resellers },
  app_catalog: { label: "Uygulama kataloğu", icon: I.Package, group: "Web", keywords: "uygulama katalog kur kurulum tek tıkla nextcloud matomo laravel statik şablon tanıtım yakında sayfası composer php uygulaması bulut dosya analitik", roles: ["viewer"], after: "apps", Component: AppCatalog },
};
