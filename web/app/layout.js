import "./globals.css";
import "../components/ingot/shell/shell.css";
import "../components/ingot/shell/theme.css";
import "../components/ingot/shell/experience.css";
export const metadata = { title: "bektOS Panel", description: "Ücretsiz, modern hosting paneli" };
export default function RootLayout({ children }) {
  return (<html lang="tr"><body>{children}</body></html>);
}
