// Adres tabanlı yönlendirme: sayfa durumu adres çubuğundaki "#/..." parçasında tutulur (geri/ileri düğmesi ve derin bağlantı).
// Statik dışa aktarım olduğu için sunucu yolları yerine hash kullanılır; sunucuda ek yönlendirme gerekmez.
//   #/sites            -> { page: "sites" }
//   #/site/12          -> { page: "site", siteId: 12 }
//   #/site/12/domains  -> { page: "site", siteId: 12, sub: "domains" }   (site sekmesi)
//   #/settings/api     -> { page: "settings", sub: "api" }               (ayarlar sekmesi)
const PAGE = /^[a-z][a-z0-9_]{0,40}$/;
const SUB = /^[a-z][a-z0-9_-]{0,30}$/;

export function parseHash(hash) {
  const raw = String(hash || "").replace(/^#\/?/, "").split("?")[0];
  const [page, a, b] = raw.split("/").map((x) => { try { return decodeURIComponent(x); } catch { return ""; } });
  if (!page || !PAGE.test(page)) return { page: null, siteId: null, sub: "" };
  if (page === "site") {
    const id = /^[1-9][0-9]{0,9}$/.test(a || "") ? Number(a) : null;
    return { page, siteId: id, sub: id && SUB.test(b || "") ? b : "" };
  }
  return { page, siteId: null, sub: SUB.test(a || "") ? a : "" };
}

export function buildHash({ page, siteId = null, sub = "" }) {
  if (!page) return "#/";
  if (page === "site") return "#/site" + (siteId ? "/" + siteId + (sub && sub !== "overview" ? "/" + sub : "") : "");
  return "#/" + page + (sub ? "/" + sub : "");
}
