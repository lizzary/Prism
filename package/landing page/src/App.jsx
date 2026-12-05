// The page, top to bottom: the painting and the app it belongs to, then a chapter for each thing Prism does.
import { I18nProvider } from './i18n/index.jsx';
import { TopBar } from './sections/TopBar.jsx';
import { Hero } from './sections/Hero.jsx';
import { Folders } from './sections/Folders.jsx';
import { Organize } from './sections/Organize.jsx';
import { Board } from './sections/Board.jsx';
import { Look } from './sections/Look.jsx';
import { Index } from './sections/Index.jsx';
import { Find } from './sections/Find.jsx';
import { Assistants } from './sections/Assistants.jsx';
import { Keep } from './sections/Keep.jsx';
import { Anywhere } from './sections/Anywhere.jsx';
import { Inside } from './sections/Inside.jsx';
import { Download } from './sections/Download.jsx';
import { Footer } from './sections/Footer.jsx';
import { NightSky } from './components/NightSky.jsx';

export function App() {
  return (
    <I18nProvider>
      <NightSky />
      <TopBar />
      <main>
        <Hero />
        <Folders />
        <Organize />
        <Board />
        <Look />
        <Index />
        <Find />
        <Assistants />
        <Keep />
        <Anywhere />
        <Inside />
        <Download />
      </main>
      <Footer />
    </I18nProvider>
  );
}
