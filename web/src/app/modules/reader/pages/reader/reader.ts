import { DOCUMENT, NgStyle } from '@angular/common';
import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  ElementRef,
  computed,
  effect,
  inject,
  signal,
  viewChild
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { ActivatedRoute, Router, UrlTree } from '@angular/router';

import { LanguageService } from '@app/services/i18n/language.service';
import { readerBackTarget } from '../../readable-formats';
import { ReaderAnnotationSession } from '../../reader-annotation-session';
import { readerOverlayVars, themePalette } from '../../reader-theme';
import { bookStyles } from '../../viewers/foliate/book-styles';
import type {
  ReaderFootnoteDetail,
  ReaderFootnoteView,
  ReaderOpenCallbacks,
  ReaderTocItem
} from '../../reader-contract';
import { ReaderPrefsService } from '../../reader-prefs';
import { ReaderPreload } from '../../reader-preload';
import { ReaderProgressService } from '../../reader-progress';
import { ReaderSearchSession } from '../../reader-search-session';
import { ReaderSession } from '../../reader-session';
import { ReaderSourceService } from '../../reader-source';
import { ReaderViewerRegistry } from '../../reader-viewer.registry';
import { FoliateInputController } from '../../viewers/foliate/foliate-input';
import { ReaderAnnotationsDrawer } from '../../components/annotations-drawer/annotations-drawer';
import { ReaderAnnotationNoteDialog } from '../../components/annotation-note-dialog/annotation-note-dialog';
import { ReaderAnnotationOverlay } from '../../components/annotation-overlay/annotation-overlay';
import { ReaderComicHud } from '../../components/reader-comic-hud/reader-comic-hud';
import { ReaderFootnoteSheet } from '../../components/reader-footnote-sheet/reader-footnote-sheet';
import { ReaderFooter } from '../../components/reader-footer/reader-footer';
import { ReaderHeader } from '../../components/reader-header/reader-header';
import { ReaderSearchDrawer } from '../../components/reader-search-drawer/reader-search-drawer';
import { ReaderSettingsDrawer } from '../../components/reader-settings-drawer/reader-settings-drawer';
import { ReaderStateOverlay } from '../../components/reader-state-overlay/reader-state-overlay';
import { ReaderTocDrawer } from '../../components/reader-toc-drawer/reader-toc-drawer';

/** Оболочка читалки: композиция session, общего хрома и capability-компонентов. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-reader',
  providers: [
    ReaderSession,
    ReaderSourceService,
    ReaderViewerRegistry,
    ReaderProgressService,
    ReaderPreload,
    ReaderAnnotationSession,
    ReaderSearchSession
  ],
  imports: [
    NgStyle,
    ReaderHeader,
    ReaderFooter,
    ReaderTocDrawer,
    ReaderSettingsDrawer,
    ReaderStateOverlay,
    ReaderAnnotationsDrawer,
    ReaderSearchDrawer,
    ReaderAnnotationOverlay,
    ReaderComicHud,
    ReaderAnnotationNoteDialog,
    ReaderFootnoteSheet
  ],
  templateUrl: './reader.html',
  styleUrl: './reader.scss',
  host: { '(window:keydown)': 'onKeydown($event)' }
})
export class ReaderPage {
  private readonly route = inject(ActivatedRoute);
  private readonly router = inject(Router);
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
  protected readonly session = inject(ReaderSession);
  protected readonly annotations = inject(ReaderAnnotationSession);
  protected readonly search = inject(ReaderSearchSession);
  protected readonly prefsService = inject(ReaderPrefsService);
  protected readonly languageService = inject(LanguageService);

  private readonly stage = viewChild<ElementRef<HTMLElement>>('stage');
  private readonly stageWrap = viewChild<ElementRef<HTMLElement>>('stageWrap');
  private readonly footnoteSheet = viewChild<ReaderFootnoteSheet>('footnoteSheet');

  protected readonly tocOpen = signal(false);
  protected readonly settingsOpen = signal(false);
  protected readonly headerPeek = signal(false);
  protected readonly footnote = signal<ReaderFootnoteDetail | null>(null);

  private started = false;
  private readonly input: FoliateInputController;

  protected readonly activeHeader = computed(() =>
    this.session.capabilities().comicLayout ? this.prefsService.prefs().comic.header : this.prefsService.prefs().header
  );
  protected readonly activeFooter = computed(() =>
    this.session.capabilities().comicLayout ? this.prefsService.prefs().comic.footer : this.prefsService.prefs().footer
  );
  protected readonly isFirstSection = computed(
    () => this.session.currentLocator() !== null && this.session.currentSectionIndex() === 0
  );

  /** Цвета панелей и неподвижная фоновая картинка вне документа книги. */
  protected readonly chromeVars = computed<Record<string, string>>(() => {
    const prefs = this.prefsService.prefs();
    const palette = themePalette(prefs);
    const vars: Record<string, string> = { 'background-color': palette.background };
    if (prefs.theme === 'custom' && prefs.custom.image) {
      vars['background-image'] = `url("${prefs.custom.image}")`;
      vars['background-repeat'] = prefs.custom.imageMode === 'cover' ? 'no-repeat' : 'repeat';
      vars['background-size'] = prefs.custom.imageMode === 'cover' ? 'cover' : 'auto';
      vars['background-position'] = 'center';
    }
    vars['--reader-chrome-solid-bg'] = palette.background;
    if (prefs.chrome === 'app') {
      return vars;
    }
    const text = prefs.chromeColor || palette.color;
    const accent = prefs.chromeAccent || palette.link;
    vars['--reader-chrome-bg'] = prefs.chrome === 'transparent' ? 'transparent' : palette.background;
    vars['--reader-chrome-text'] = text;
    vars['--reader-chrome-accent'] = accent;
    vars['--reader-chrome-muted'] = `color-mix(in srgb, ${text} 65%, transparent)`;
    vars['--reader-chrome-border'] = `color-mix(in srgb, ${text} 22%, transparent)`;
    return vars;
  });

  /** Та же палитра у нижнего листа сноски и аннотаций. */
  protected readonly sheetVars = computed<Record<string, string>>(() => {
    const prefs = this.prefsService.prefs();
    const palette = themePalette(prefs);
    const vars: Record<string, string> = { 'background-color': palette.background, color: palette.color };
    if (prefs.theme === 'custom' && prefs.custom.image) {
      vars['background-image'] = `url("${prefs.custom.image}")`;
      vars['background-repeat'] = prefs.custom.imageMode === 'cover' ? 'no-repeat' : 'repeat';
      vars['background-size'] = prefs.custom.imageMode === 'cover' ? 'cover' : 'auto';
      vars['background-position'] = 'center';
    }
    return vars;
  });

  constructor() {
    this.input = new FoliateInputController({
      prefs: () => this.prefsService.prefs(),
      stage: () => this.stage()?.nativeElement,
      goLeft: () => this.session.goLeft(),
      goRight: () => this.session.goRight(),
      next: () => this.session.next(),
      prev: () => this.session.prev(),
      scrollBy: (delta) => this.session.scrollBy(delta),
      onSelectionChange: (doc) => this.annotations.onSelectionChange(doc),
      onDocumentClick: () => this.annotations.onDocumentClick()
    });
    this.annotations.init({
      fileId: () => this.session.fileId,
      ready: () => this.session.state() === 'ready',
      currentLocator: () => this.session.currentLocator(),
      currentLabel: () => this.session.currentTocLabel(),
      title: () => this.session.title(),
      sectionMetas: () => this.session.sectionMetas(),
      textEngine: () => this.session.textAnnotations,
      stageWrap: () => this.stageWrap()?.nativeElement,
      topInset: () => this.topInset(),
      goTo: (locator) => this.session.goToLocator(locator)
    });
    this.search.init({
      engine: () => this.session.search,
      currentSectionIndex: () => this.session.currentSectionIndex(),
      goTo: (locator) => this.session.goToLocator(locator)
    });

    effect(() => {
      this.session.capabilities();
      const prefs = this.prefsService.prefs();
      this.session.setPreferences(prefs);
      this.footnote()?.view.renderer.setStyles(bookStyles(prefs));
    });

    // Дроверы и дропдауны читалки живут в CDK-оверлеях под <body> (вне .reader),
    // поэтому их палитру пробрасываем переменными на <html>; при уходе снимаем.
    const document = inject(DOCUMENT);
    const rootStyle = document.documentElement.style;
    const overlayVarNames: string[] = [];
    effect(() => {
      const vars = readerOverlayVars(this.prefsService.prefs());
      for (const [name, value] of Object.entries(vars)) {
        rootStyle.setProperty(name, value);
      }
      overlayVarNames.length = 0;
      overlayVarNames.push(...Object.keys(vars));
    });
    inject(DestroyRef).onDestroy(() => {
      for (const name of overlayVarNames) {
        rootStyle.removeProperty(name);
      }
    });
    // Переход на соседний выпуск серии переиспользует компонент читалки:
    // при смене fileId в маршруте открываем новый источник той же сессией.
    this.route.paramMap?.pipe(takeUntilDestroyed()).subscribe((params) => {
      const fileId = params.get('fileId') ?? '';
      if (!fileId || fileId === this.currentRouteFileId) {
        return;
      }
      this.currentRouteFileId = fileId;
      this.closeFootnote();
      this.search.clear();
      this.annotations.dismissPopups();
      this.annotations.open.set(false);
      const stage = this.stage()?.nativeElement;
      if (stage) {
        void this.open(stage);
      }
    });

    effect(() => {
      const stage = this.stage();
      if (stage && !this.started) {
        this.started = true;
        this.currentRouteFileId = this.route.snapshot.paramMap.get('fileId') ?? '';
        void this.open(stage.nativeElement);
      }
    });
  }

  private currentRouteFileId = '';

  protected backLink(): string | string[] | UrlTree {
    const params = this.route.snapshot.queryParamMap;
    const target = readerBackTarget(params.get('returnTo'), params.get('publication'));
    // Строку с query парсим в UrlTree: RouterLink-строка закодировал бы «?».
    return typeof target === 'string' ? this.router.parseUrl(target) : target;
  }

  protected retry(): void {
    this.closeFootnote();
    this.search.clear();
    void this.session.retry(this.openCallbacks()).then(() => {
      if (this.session.state() === 'ready') {
        void this.annotations.load();
      }
    });
  }

  protected onStageClick(event: MouseEvent): void {
    // Комиксный и PDF viewer сами обрабатывают клики/зоны и свои ссылки.
    if (this.session.capabilities().comicLayout || this.session.capabilities().pdfLayout) {
      return;
    }
    this.input.onStageClick(event);
  }

  protected goToNextIssue(): void {
    const fileId = this.session.nextIssueFileId();
    if (fileId) {
      this.navigateToIssue(fileId, this.session.nextIssueFormat());
    }
  }

  protected goToPreviousIssue(): void {
    const fileId = this.session.previousIssueFileId();
    if (fileId) {
      this.navigateToIssue(fileId, this.session.previousIssueFormat());
    }
  }

  protected toggleComicZoomPan(): void {
    this.prefsService.updateComic({ zoomPanEnabled: !this.prefsService.prefs().comic.zoomPanEnabled });
  }

  private navigateToIssue(fileId: string, format?: string | null, publicationId?: string): void {
    const params = this.route.snapshot.queryParamMap;
    void this.router.navigate(['/read', fileId], {
      queryParams: {
        format: format || params.get('format') || 'cbz',
        publication: publicationId ?? undefined,
        returnTo: params.get('returnTo') ?? undefined
      }
    });
  }

  protected onSeek(value: number): void {
    this.session.goToFraction(value / 100);
  }

  protected goToTocItem(item: ReaderTocItem): void {
    if (item.href) {
      this.session.goTo(item.href);
    }
  }

  protected openSearch(): void {
    if (this.session.state() !== 'ready' || !this.session.capabilities().search) {
      return;
    }
    this.tocOpen.set(false);
    this.settingsOpen.set(false);
    this.annotations.open.set(false);
    this.search.openSearch();
  }

  private isSearchShortcut(event: KeyboardEvent): boolean {
    return (
      (event.ctrlKey || event.metaKey) &&
      !event.altKey &&
      !event.shiftKey &&
      // code — чтобы Ctrl+F работал и в русской раскладке, где key === 'а'.
      (event.code === 'KeyF' || event.key.toLowerCase() === 'f')
    );
  }

  protected closeFootnote(): void {
    const note = this.footnote();
    if (note) {
      note.view.close?.();
      note.view.remove();
      this.footnote.set(null);
    }
  }

  protected goToFootnote(note: ReaderFootnoteDetail): void {
    this.closeFootnote();
    this.session.goTo(note.href);
  }

  protected onKeydown(event: KeyboardEvent): void {
    if (this.annotations.noteDraft()) {
      return;
    }
    if (this.isSearchShortcut(event)) {
      if (this.session.state() === 'ready' && this.session.capabilities().search) {
        event.preventDefault();
        this.openSearch();
      }
      return;
    }
    if (this.annotations.selection() || this.annotations.peek()) {
      if (event.key === 'Escape') {
        event.preventDefault();
        this.annotations.dismissPopups();
      }
      return;
    }
    if (this.footnote()) {
      if (event.key === 'Escape') {
        event.preventDefault();
        this.closeFootnote();
      }
      return;
    }
    if (this.search.open()) {
      // Ввод и Enter в поле обрабатывает сам дровер; Esc и прочие клавиши
      // не должны листать книгу под открытым поиском.
      if (event.key === 'Escape') {
        event.preventDefault();
        this.search.clear();
      }
      return;
    }
    if (this.tocOpen() || this.settingsOpen() || this.annotations.open()) {
      return;
    }
    if (event.key === 'Escape' && this.search.hasActiveSearch()) {
      event.preventDefault();
      this.search.clear();
      return;
    }
    const target = event.target as HTMLElement | null;
    const interactive =
      target && typeof target.closest === 'function'
        ? target.closest('input, textarea, select, button, a, [contenteditable="true"]')
        : null;
    if (event.key === 'Enter' && this.search.hasActiveSearch() && !interactive) {
      event.preventDefault();
      if (event.shiftKey) {
        this.search.prev();
      } else {
        this.search.next();
      }
      return;
    }
    if (target && ['INPUT', 'TEXTAREA', 'SELECT'].includes(target.tagName)) {
      return;
    }
    if (
      this.session.capabilities().zoom &&
      (this.session.capabilities().pdfLayout || this.prefsService.prefs().comic.zoomPanEnabled) &&
      !event.ctrlKey &&
      !event.metaKey &&
      !event.altKey
    ) {
      if (event.key === '+' || event.key === '=') {
        event.preventDefault();
        this.session.zoomIn();
        return;
      }
      if (event.key === '-' || event.key === '_') {
        event.preventDefault();
        this.session.zoomOut();
        return;
      }
      if (event.key === '0') {
        event.preventDefault();
        this.session.resetZoom();
        return;
      }
    }
    const comic = this.session.capabilities().comicLayout;
    switch (event.key) {
      case 'ArrowLeft':
      case 'PageUp':
        event.preventDefault();
        if (comic) {
          this.session.goLeft();
        } else {
          this.session.prev();
        }
        break;
      case 'ArrowRight':
      case 'PageDown':
      case ' ':
        event.preventDefault();
        if (comic) {
          this.session.goRight();
        } else {
          this.session.next();
        }
        break;
    }
  }

  private async open(host: HTMLElement): Promise<void> {
    await this.session.open(
      host,
      {
        fileId: this.route.snapshot.paramMap.get('fileId') ?? '',
        format: (this.route.snapshot.queryParamMap.get('format') ?? '').toLowerCase() || 'fb2',
        publicationId: this.route.snapshot.queryParamMap.get('publication') ?? ''
      },
      this.openCallbacks()
    );
    if (this.session.state() === 'ready') {
      void this.annotations.load();
    }
  }

  private openCallbacks(): ReaderOpenCallbacks {
    return {
      onRelocate: () => this.annotations.onRelocate(),
      onLoad: (doc) => this.input.attach(doc),
      onRendererRelocate: (detail) => this.input.onRendererRelocate(detail),
      onFootnoteBeforeRender: (view) => this.onFootnoteBeforeRender(view),
      onFootnote: (detail) => this.footnote.set(detail),
      navigateFootnotes: () => this.prefsService.prefs().footnoteMode === 'navigate',
      onAnnotationHit: (hit) => this.annotations.onAnnotationHit(hit),
      onNavigateFile: (fileId, publicationId) => this.navigateToIssue(fileId, null, publicationId)
    };
  }

  private onFootnoteBeforeRender(view: ReaderFootnoteView): void {
    view.style.display = 'block';
    view.style.width = '100%';
    view.style.height = '100%';
    view.addEventListener('link', (event) => {
      event.preventDefault();
      const href = (event as CustomEvent<{ href: string }>).detail.href;
      this.closeFootnote();
      this.session.goTo(href);
    });
    view.renderer.setAttribute('flow', 'scrolled');
    view.renderer.setAttribute('margin', '12px');
    view.renderer.setStyles(bookStyles(this.prefsService.prefs()));
    // Popup-view вставляется в постоянный host до goTo движка.
    this.footnoteSheet()?.appendView(view);
  }

  private topInset(): number {
    if (this.activeHeader() !== 'hidden' || !this.headerPeek()) {
      return 0;
    }
    return this.host.nativeElement.querySelector<HTMLElement>('.reader__bar')?.offsetHeight ?? 0;
  }
}
