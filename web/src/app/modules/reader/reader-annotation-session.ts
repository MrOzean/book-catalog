import { DestroyRef, Injectable, computed, inject, signal } from '@angular/core';

import { ReaderAnnotationDoc, ReaderAnnotationsStore } from '@app/services/reading/reader-annotations';
import type { ReaderLocator } from '@app/services/reading/reader-locator';
import { ReadingStateService } from '@app/services/reading/reading.service';
import { SyncGateway } from '@app/services/sync/sync-gateway.service';
import type {
  AnnotationGroup,
  ReaderAnnotationItem,
  ReaderAnnotationPeek,
  ReaderNoteDraft,
  ReaderSelectionDraft
} from './annotation-types';
import type { ReaderAnnotationHit, ReaderSectionInfo, ReaderTextAnnotationEngine } from './reader-contract';
import { readerLocatorKey } from './reader-contract';
import type { PopupAnchor } from './popup-layout';
import { ReaderPrefsService } from './reader-prefs';

const EXCERPT_MAX_CHARS = 500;
const SELECTION_DEBOUNCE_MS = 250;

export function truncateExcerpt(text: string, max: number = EXCERPT_MAX_CHARS): string {
  const trimmed = text.trim();
  if (trimmed.length <= max) {
    return trimmed;
  }
  return `${trimmed.slice(0, max - 1).trimEnd()}…`;
}

interface ReaderAnnotationSessionOptions {
  fileId: () => string;
  ready: () => boolean;
  currentLocator: () => ReaderLocator | null;
  currentLabel: () => string;
  title: () => string;
  sectionMetas: () => ReaderSectionInfo[];
  textEngine: () => ReaderTextAnnotationEngine | undefined;
  stageWrap: () => HTMLElement | undefined;
  topInset: () => number;
  goTo: (locator: ReaderLocator) => void;
}

/** Личные аннотации открытой книги и их взаимодействие с capability движка. */
@Injectable()
export class ReaderAnnotationSession {
  private readonly store = inject(ReaderAnnotationsStore);
  private readonly sync = inject(SyncGateway);
  private readonly reading = inject(ReadingStateService);
  private readonly destroyRef = inject(DestroyRef);
  protected readonly prefsService = inject(ReaderPrefsService);

  readonly annotationsEnabled = this.reading.enabled;
  readonly annotations = signal<ReaderAnnotationItem[]>([]);
  readonly open = signal(false);
  readonly sort = signal<'book' | 'date'>('book');
  readonly selection = signal<ReaderSelectionDraft | null>(null);
  readonly peek = signal<ReaderAnnotationPeek | null>(null);
  readonly noteDraft = signal<ReaderNoteDraft | null>(null);

  readonly bookmarked = computed(() => {
    const current = this.options.currentLocator();
    return !!current && this.annotations().some(
      (item) => item.kind === 'bookmark' && readerLocatorKey(item.locator) === readerLocatorKey(current)
    );
  });
  readonly sectionCount = computed(() => this.options.sectionMetas().length);
  readonly grouped = computed<AnnotationGroup[]>(() => {
    const list = this.annotations();
    if (this.sort() === 'date') {
      const items = [...list].sort((a, b) => b.createdAt.localeCompare(a.createdAt));
      return items.length ? [{ key: 'date', title: '', sectionIndex: null, items }] : [];
    }
    const metas = new Map(this.options.sectionMetas().map((meta) => [meta.index, meta]));
    const byKey = new Map<string, AnnotationGroup>();
    for (const item of [...list].sort((a, b) => this.compareAnnotations(a, b))) {
      const key = item.sectionIndex !== null ? `sec-${item.sectionIndex}` : 'other';
      let group = byKey.get(key);
      if (!group) {
        const meta = item.sectionIndex !== null ? metas.get(item.sectionIndex) : undefined;
        group = { key, title: meta?.label ?? '', sectionIndex: item.sectionIndex, items: [] };
        byKey.set(key, group);
      }
      group.items.push(item);
    }
    return [...byKey.values()].sort((a, b) => (a.sectionIndex ?? Infinity) - (b.sectionIndex ?? Infinity));
  });

  private options!: ReaderAnnotationSessionOptions;
  private selectionTimer: ReturnType<typeof setTimeout> | null = null;
  private selectionDoc: Document | null = null;
  private peekOpenedAt = 0;
  private readonly drawnLocators = new Set<string>();

  constructor() {
    this.destroyRef.onDestroy(() => {
      if (this.selectionTimer !== null) {
        clearTimeout(this.selectionTimer);
      }
      this.unsubscribeSync?.();
      if (this.store.onSynced) {
        this.store.onSynced = undefined;
      }
    });
  }

  private unsubscribeSync: (() => void) | undefined;

  init(options: ReaderAnnotationSessionOptions): void {
    this.options = options;
    this.store.onSynced = (fileId) => {
      if (fileId === this.options.fileId()) {
        void this.refreshLocal();
      }
    };
    this.unsubscribeSync?.();
    this.unsubscribeSync = this.sync.onDidApply((event) => {
      if (event.entityType === 'annotation' && event.entityId && this.options.fileId()) {
        void this.store.listLocal(this.options.fileId()).then((docs) => {
          if (docs.some((doc) => doc.id === event.entityId || event.operation === 'delete')) {
            void this.refreshLocal();
          }
        });
      }
    });
  }

  async load(): Promise<void> {
    if (!this.annotationsEnabled() || !this.options.fileId()) {
      return;
    }
    const fileId = this.options.fileId();
    const local = await this.store.listLocal(fileId);
    if (this.options.fileId() === fileId) {
      this.apply(local);
    }
    const merged = await this.store.reconcile(fileId);
    if (this.options.fileId() === fileId) {
      this.apply(merged);
    }
  }

  onRelocate(): void {
    this.selection.set(null);
    this.peek.set(null);
  }

  onSelectionChange(doc: Document): void {
    if (this.selectionTimer !== null) {
      clearTimeout(this.selectionTimer);
    }
    this.selectionTimer = setTimeout(() => {
      this.selectionTimer = null;
      this.updateSelection(doc);
    }, SELECTION_DEBOUNCE_MS);
  }

  onDocumentClick(): void {
    if (this.peek() && Date.now() - this.peekOpenedAt > 100) {
      this.peek.set(null);
    }
  }

  onAnnotationHit(hit: ReaderAnnotationHit): void {
    const key = readerLocatorKey(hit.locator);
    const item = this.annotations().find((annotation) => readerLocatorKey(annotation.locator) === key);
    if (!item || !hit.doc) {
      return;
    }
    const position = this.popupPosition(hit.doc, hit.range);
    if (!position) {
      return;
    }
    this.peekOpenedAt = Date.now();
    this.peek.set({ annotation: item, ...position });
  }

  highlightSelection(color: string): void {
    const draft = this.selection();
    if (!draft) {
      return;
    }
    this.selection.set(null);
    this.clearBookSelection();
    void this.create({ kind: 'highlight', locator: draft.locator, color, excerpt: draft.text });
  }

  onCustomColor(color: string, target: 'selection' | 'peek'): void {
    if (!color) {
      return;
    }
    this.prefsService.update({ customHighlightColor: color });
    if (target === 'selection') {
      this.highlightSelection(color);
    } else {
      const peek = this.peek();
      if (peek) {
        void this.changeColor(peek.annotation, color);
      }
    }
  }

  noteFromSelection(): void {
    const draft = this.selection();
    if (!draft) {
      return;
    }
    this.selection.set(null);
    this.clearBookSelection();
    this.noteDraft.set({ mode: 'create', locator: draft.locator, excerpt: draft.text, text: '' });
  }

  toggleBookmark(): void {
    const locator = this.options.currentLocator();
    if (!locator || !this.annotationsEnabled()) {
      return;
    }
    const key = readerLocatorKey(locator);
    const existing = this.annotations().find(
      (item) => item.kind === 'bookmark' && readerLocatorKey(item.locator) === key
    );
    if (existing) {
      void this.remove(existing);
      return;
    }
    const excerpt = truncateExcerpt(this.options.currentLabel() || this.options.title());
    void this.create({ kind: 'bookmark', locator, excerpt });
  }

  goToAnnotation(item: ReaderAnnotationItem): void {
    this.peek.set(null);
    this.open.set(false);
    this.options.goTo(item.locator);
  }

  async changeColor(item: ReaderAnnotationItem, color: string): Promise<void> {
    if (item.color === color) {
      return;
    }
    const updated = await this.store.update(item.id, { color });
    if (!updated) {
      return;
    }
    const next = { ...item, color };
    this.annotations.update((list) => list.map((entry) => (entry.id === item.id ? next : entry)));
    this.peek.update((peek) => (peek?.annotation.id === item.id ? { ...peek, annotation: next } : peek));
    this.draw(next);
  }

  editNote(item: ReaderAnnotationItem): void {
    this.peek.set(null);
    this.noteDraft.set({ mode: 'edit', annotationId: item.id, excerpt: item.excerpt, text: item.body });
  }

  saveNoteDraft(): void {
    const draft = this.noteDraft();
    const text = draft?.text.trim() ?? '';
    if (!draft || !text) {
      return;
    }
    this.noteDraft.set(null);
    if (draft.mode === 'create' && draft.locator) {
      void this.create({ kind: 'note', locator: draft.locator, excerpt: draft.excerpt ?? '', body: text });
      return;
    }
    if (draft.mode === 'edit' && draft.annotationId) {
      const annotationId = draft.annotationId;
      void this.store.update(annotationId, { body: text }).then((updated) => {
        if (updated) {
          this.annotations.update((list) =>
            list.map((entry) => (entry.id === annotationId ? { ...entry, kind: updated.kind, body: updated.body } : entry))
          );
        }
      });
    }
  }

  async remove(item: ReaderAnnotationItem): Promise<void> {
    if (!(await this.store.remove(item.id))) {
      return;
    }
    this.annotations.update((list) => list.filter((entry) => entry.id !== item.id));
    const key = readerLocatorKey(item.locator);
    this.drawnLocators.delete(key);
    this.options.textEngine()?.removeAnnotation(item.locator);
    this.peek.update((peek) => (peek?.annotation.id === item.id ? null : peek));
  }

  dismissPopups(): void {
    this.selection.set(null);
    this.peek.set(null);
  }

  private async refreshLocal(): Promise<void> {
    if (!this.annotationsEnabled() || !this.options.fileId()) {
      return;
    }
    const fileId = this.options.fileId();
    const local = await this.store.listLocal(fileId);
    if (this.options.fileId() === fileId) {
      this.apply(local);
    }
  }

  private apply(docs: ReaderAnnotationDoc[]): void {
    const previousItems = this.annotations();
    const items = docs.map((doc) => this.toItem(doc));
    this.annotations.set(items);
    const active = new Set<string>();
    for (const item of items) {
      if (item.kind !== 'bookmark') {
        const key = readerLocatorKey(item.locator);
        active.add(key);
        this.draw(item);
      }
    }
    for (const key of this.drawnLocators) {
      if (!active.has(key)) {
        const previous = previousItems.find((item) => readerLocatorKey(item.locator) === key);
        if (previous) {
          this.options.textEngine()?.removeAnnotation(previous.locator);
        }
      }
    }
    this.drawnLocators.clear();
    for (const key of active) {
      this.drawnLocators.add(key);
    }
    void this.resolveFractions(items);
  }

  private async resolveFractions(items: ReaderAnnotationItem[]): Promise<void> {
    const engine = this.options.textEngine();
    if (!engine) {
      return;
    }
    const fileId = this.options.fileId();
    const resolved = await Promise.all(
      items.map(async (item) => [item.id, await engine.fractionOf(item.locator)] as const)
    );
    if (this.options.fileId() !== fileId) {
      return;
    }
    const fractions = new Map(resolved.filter((entry): entry is readonly [string, number] => entry[1] !== null));
    if (!fractions.size) {
      return;
    }
    this.annotations.update((list) =>
      list.map((item) => (fractions.has(item.id) ? { ...item, fraction: fractions.get(item.id)! } : item))
    );
  }

  private toItem(doc: ReaderAnnotationDoc): ReaderAnnotationItem {
    const engine = this.options.textEngine();
    const sectionIndex = engine?.sectionIndexOf(doc.locator) ?? null;
    const fraction = sectionIndex !== null
      ? this.options.sectionMetas().find((meta) => meta.index === sectionIndex)?.fraction ?? null
      : null;
    return {
      id: doc.id,
      kind: doc.kind,
      locator: doc.locator,
      color: doc.color,
      excerpt: doc.excerpt,
      body: doc.body,
      createdAt: doc.createdAt,
      sectionIndex,
      fraction
    };
  }

  private draw(item: ReaderAnnotationItem): void {
    if (item.kind === 'bookmark') {
      return;
    }
    this.drawnLocators.add(readerLocatorKey(item.locator));
    this.options.textEngine()?.addAnnotation({ locator: item.locator, kind: item.kind, color: item.color });
  }

  private popupPosition(
    doc: Document,
    range: Range
  ): { x: number; y: number; above: boolean; anchor: PopupAnchor } | null {
    const frame = doc.defaultView?.frameElement;
    const wrap = this.options.stageWrap();
    if (!frame || !wrap) {
      return null;
    }
    const frameRect = frame.getBoundingClientRect();
    const wrapRect = wrap.getBoundingClientRect();
    const rect = range.getBoundingClientRect();
    const x = frameRect.left - wrapRect.left + rect.left;
    const y = frameRect.top - wrapRect.top + rect.top;
    const bottom = frameRect.top - wrapRect.top + rect.bottom;
    const topInset = this.options.topInset();
    const maxX = Math.max(wrapRect.width - 240 - 8, 8);
    return {
      x: Math.min(Math.max(x, 8), maxX),
      y: Math.max(y, topInset + 8),
      above: y >= topInset + 96,
      anchor: { x, y, bottom, width: rect.width }
    };
  }

  private updateSelection(doc: Document): void {
    const engine = this.options.textEngine();
    if (!this.annotationsEnabled() || !this.options.ready() || !engine) {
      return;
    }
    const selection = doc.getSelection();
    const text = selection?.toString().trim() ?? '';
    if (!selection || selection.isCollapsed || selection.rangeCount === 0 || !text) {
      this.selection.set(null);
      return;
    }
    const range = selection.getRangeAt(0);
    const locator = engine.locatorForRange(doc, range);
    const position = locator ? this.popupPosition(doc, range) : null;
    if (!locator || !position) {
      this.selection.set(null);
      return;
    }
    this.selectionDoc = doc;
    this.selection.set({ locator, text: truncateExcerpt(text), ...position });
  }

  private clearBookSelection(): void {
    this.selectionDoc?.getSelection()?.removeAllRanges();
    this.selectionDoc = null;
  }

  private async create(input: {
    kind: 'bookmark' | 'highlight' | 'note';
    locator: ReaderLocator;
    color?: string;
    excerpt?: string;
    body?: string;
  }): Promise<void> {
    const created = await this.store.create({
      fileId: this.options.fileId(),
      kind: input.kind,
      locator: input.locator,
      color: input.color,
      excerpt: truncateExcerpt(input.excerpt ?? ''),
      body: input.body
    });
    if (!created) {
      return;
    }
    const item = this.toItem(created);
    this.annotations.update((list) => [...list.filter((entry) => entry.id !== item.id), item]);
    this.draw(item);
    void this.resolveFractions([item]);
  }

  private compareAnnotations(a: ReaderAnnotationItem, b: ReaderAnnotationItem): number {
    try {
      const result = this.options.textEngine()?.compare(a.locator, b.locator) ?? 0;
      if (result !== 0) {
        return result;
      }
    } catch {
      // Битый локатор — упорядочиваем по времени создания.
    }
    return a.createdAt.localeCompare(b.createdAt);
  }
}
