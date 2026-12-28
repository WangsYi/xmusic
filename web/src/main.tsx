import React from 'react';
import ReactDOM from 'react-dom/client';
import App from './App';
import { AuthProvider } from './store/authStore';
import { PlayerProvider } from './store/playerStore';
import { isNativeAudioAvailable } from './audio/nativeBridge';
import { DesktopLyricsWindow } from './pages/DesktopLyricsWindow';
import { MiniPlayerWindow } from './pages/MiniPlayerWindow';
import './index.css';

const normalizedPath = window.location.pathname.replace(/\/+$/, '') || '/';
const isDesktopLyricsRoute = normalizedPath === '/desktop-lyrics';
const isMiniPlayerRoute = normalizedPath === '/mini-player';
const isDesktopOverlayRoute = isDesktopLyricsRoute || isMiniPlayerRoute;

if (isDesktopOverlayRoute) {
  // Prepare 100% transparent frameless viewport synchronously before first paint
  document.documentElement.style.background = 'transparent';
  document.documentElement.style.backgroundColor = 'transparent';
  document.documentElement.style.overflow = 'hidden';
  document.body.classList.remove('bg-[#0D0D0F]');
  document.body.style.background = 'transparent';
  document.body.style.backgroundColor = 'transparent';
  document.body.style.overflow = 'hidden';
  document.body.style.margin = '0';
  const rootEl = document.getElementById('root');
  if (rootEl) {
    rootEl.style.background = 'transparent';
    rootEl.style.backgroundColor = 'transparent';
  }
} else if ('serviceWorker' in navigator && !isNativeAudioAvailable()) {
  window.addEventListener('load', () => {
    navigator.serviceWorker
      .register('/sw.js')
      .then((reg) => {
        let lastCheck = Date.now();
        document.addEventListener('visibilitychange', () => {
          if (document.visibilityState === 'visible' && Date.now() - lastCheck > 5 * 60 * 1000) {
            lastCheck = Date.now();
            void reg.update().catch(() => {});
          }
        });
      })
      .catch(() => {
        // Ignore registration failures in unsupported or non-secure dev contexts.
      });
  });
}

ReactDOM.createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    {isDesktopLyricsRoute ? (
      <DesktopLyricsWindow />
    ) : isMiniPlayerRoute ? (
      <MiniPlayerWindow />
    ) : (
      <AuthProvider>
        <PlayerProvider>
          <App />
        </PlayerProvider>
      </AuthProvider>
    )}
  </React.StrictMode>,
);
