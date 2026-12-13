"use client";
import { SessionsPanel, LoginsPanel } from "./account_parts";

// Oturumlarım (her rol): kendi hesabınızın açık oturumları ve giriş geçmişi (zaman, IP, başarı).
// Tanımadığınız bir giriş görürseniz oturumu sonlandırın ve parolanızı değiştirin (Ayarlar).
// Veri: GET/DELETE /me/sessions, DELETE /me/sessions/{id}, GET /me/logins.
export function MySessionCards({ ui, api }) {
  const { Card, Note } = ui;
  return <>
    <Card title="Açık oturumlar" sub="Bu oturum dışındakileri tek tek ya da toplu kapatabilirsiniz.">
      <SessionsPanel ui={ui} api={api} base="/me" self />
    </Card>
    <Card title="Giriş geçmişi" sub="Hesabınıza yapılan başarılı girişler ve başarısız denemeler.">
      <LoginsPanel ui={ui} api={api} base="/me/logins" />
      <Note>Kayıtlar en çok 180 gün tutulur.</Note>
    </Card>
  </>;
}

export default function MySessions({ ui, api }) {
  const { PageHeader } = ui;
  return <>
    <PageHeader title="Oturumlarım" sub="Hesabınızın açık oturumları ve son girişleri. Tanımadığınız bir oturum görürseniz sonlandırın ve parolanızı değiştirin." />
    <MySessionCards ui={ui} api={api} />
  </>;
}
