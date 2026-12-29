// Стили PdfViewer вводятся <style> внутри корня viewer и удаляются при destroy.
// Селекторы ограничены классом .pdf-viewer (не глобальный CSS приложения), цвета —
// через var(--reader-chrome-*) и var(--color-*) с запасными значениями.
export const PDF_VIEWER_CSS = `
.pdf-viewer {
  position: absolute;
  inset: 0;
  overflow: hidden;
  background: var(--reader-chrome-solid-bg, var(--color-background));
  color: var(--reader-chrome-text, var(--color-text));
  user-select: none;
}
.pdf-viewer__viewport {
  position: absolute;
  inset: 0;
  overflow: auto;
  touch-action: pan-x pan-y;
  overscroll-behavior: contain;
}
.pdf-viewer__pages {
  position: relative;
  box-sizing: border-box;
  padding: 12px;
  gap: 8px;
}
.pdf-viewer[data-flow='paginated'] .pdf-viewer__pages {
  display: flex;
  flex-direction: row;
  align-items: flex-start;
  justify-content: center;
  width: max-content;
  min-width: 100%;
  min-height: 100%;
  margin: 0 auto;
}
.pdf-viewer[data-flow='paginated'][data-fit='screen'] .pdf-viewer__pages {
  align-items: center;
}
.pdf-viewer[data-flow='scrolled'] .pdf-viewer__pages {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
}
.pdf-viewer__slot {
  position: relative;
  flex-shrink: 0;
  overflow: hidden;
  background: var(--color-surface, #ffffff);
  box-shadow: 0 2px 10px color-mix(in srgb, var(--color-text, #222222) 20%, transparent);
}
.pdf-viewer[data-flow='scrolled'] .pdf-viewer__slot {
  margin: 0 auto;
}
.pdf-viewer__slot[data-ready='true'] {
  background: transparent;
}
.pdf-viewer__canvas {
  position: absolute;
  display: block;
}
.pdf-viewer[data-invert='true'] .pdf-viewer__canvas {
  filter: invert(1) hue-rotate(180deg);
}
.pdf-viewer__links,
.pdf-viewer__highlights {
  position: absolute;
  pointer-events: none;
}
.pdf-viewer__link {
  position: absolute;
  display: block;
  pointer-events: auto;
  border-radius: 2px;
  cursor: pointer;
}
.pdf-viewer__link:hover {
  background: color-mix(in srgb, var(--reader-chrome-accent, var(--color-accent)) 14%, transparent);
  outline: 1px solid color-mix(in srgb, var(--reader-chrome-accent, var(--color-accent)) 40%, transparent);
}
.pdf-viewer__highlight {
  position: absolute;
  pointer-events: none;
  border-radius: 2px;
  background: rgba(255, 208, 0, 0.34);
}
.pdf-viewer__highlight--active {
  background: rgba(255, 130, 0, 0.58);
  outline: 1px solid rgba(230, 100, 0, 0.85);
}
.pdf-viewer__placeholder {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 10px;
  padding: 12px;
  box-sizing: border-box;
  font-size: 13px;
  text-align: center;
  color: var(--reader-chrome-text, var(--color-text));
  opacity: 0.75;
  background: var(--color-surface, transparent);
}
.pdf-viewer__spinner {
  width: 22px;
  height: 22px;
  flex: none;
  border: 2px solid var(--reader-chrome-border, var(--color-border));
  border-top-color: var(--reader-chrome-accent, var(--color-accent));
  border-radius: 50%;
  animation: pdf-viewer-spin 0.8s linear infinite;
}
.pdf-viewer__retry {
  padding: 4px 14px;
  border: 1px solid var(--reader-chrome-accent, var(--color-accent));
  border-radius: var(--radius-card, 6px);
  background: transparent;
  color: var(--reader-chrome-text, var(--color-text));
  cursor: pointer;
}
@media (prefers-reduced-motion: reduce) {
  .pdf-viewer__spinner {
    animation: none;
  }
}
@keyframes pdf-viewer-spin {
  to { transform: rotate(360deg); }
}
`;
