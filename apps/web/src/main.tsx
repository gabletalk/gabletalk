import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import './theme/tokens.generated.css';
import './styles/base.css';
import './styles/app.css';
import './styles/admin.css';
import App from './App';
import { brand } from './brand.generated';
import { getLocale, setLocale } from './i18n';
import { applySavedPanelWidth } from './components/PanelResizer';
import { installTitleBar } from './lib/desktop';
import { applyCachedAppearance } from './lib/theme';

applyCachedAppearance();
applySavedPanelWidth();
installTitleBar();
setLocale(getLocale());
document.title = brand.name;
// favicon from the brand configuration (SVG or PNG logo)
const favicon = Object.assign(document.createElement('link'), { rel: 'icon', href: brand.logoUrl });
document.head.appendChild(favicon);
createRoot(document.getElementById('root')!).render(<StrictMode><App /></StrictMode>);
