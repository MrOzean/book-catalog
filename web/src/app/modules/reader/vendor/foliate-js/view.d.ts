/**
 * Декларация типов для вендоренного foliate-js (апстрим типов не поставляет).
 * Описано только используемое Book Catalog подмножество API view.js;
 * при обновлении вендора сверить с view.js (см. VENDORED.md).
 */

/** Элемент оглавления (book.toc). */
export interface TocItem {
    label?: string
    href?: string
    subitems?: TocItem[] | null
}

/** Автор/переводчик в метаданных книги. */
export interface Contributor {
    name?: string
    sortAs?: string | null
}

/**
 * Метаданные книги. title у EPUB — language map ({ [lang]: string })
 * или строка, у FB2 — строка; author — массив Contributor.
 */
export interface BookMetadata {
    title?: unknown
    author?: unknown
    language?: string
    publisher?: unknown
    published?: unknown
    description?: unknown
}

export interface Book {
    metadata?: BookMetadata
    toc?: TocItem[] | null
    pageList?: TocItem[] | null
    dir?: string
    rendition?: { layout?: string }
    sections: Array<{ linear?: string; size?: number; createDocument?: () => Promise<Document> }>
    isExternal?: (href: string) => boolean
}

/**
 * Сырое событие relocate рендерера (paginator), до обработки View:
 * содержит причину и, в режиме прокрутки, края секции (патч book-catalog).
 */
export interface RendererRelocateDetail {
    /** 'page' | 'snap' | 'scroll' | 'navigation' | 'anchor' | 'selection'. */
    reason?: string
    fraction?: number
    index?: number
    /** Край секции в режиме прокрутки (патч book-catalog). */
    atStart?: boolean
    atEnd?: boolean
}

/** Позиция чтения из события relocate и lastLocation. */
export interface Location {
    /** Общий прогресс книги 0..1 (по размерам секций). */
    fraction?: number
    /** Доля текущей секции 0..1. */
    sectionFraction?: number
    cfi?: string
    tocItem?: TocItem | null
    pageItem?: TocItem | null
    range?: Range | null
}

/**
 * Аннотация движка: value — CFI (для выделения — CFI-диапазон). Остальные
 * поля прикладные (kind/color/…): движок их не читает, но пробрасывает
 * в события draw-annotation/show-annotation.
 */
export interface ViewAnnotation {
    value: string
    [key: string]: unknown
}

/** Событие draw-annotation: приложение рисует аннотацию через draw(). */
export interface DrawAnnotationDetail {
    draw: (
        func: (rects: DOMRect[], options?: Record<string, unknown>) => SVGElement,
        options?: Record<string, unknown>
    ) => void
    annotation: ViewAnnotation
    doc: Document | null
    range: Range
}

/** Событие show-annotation: клик по нарисованной аннотации в тексте. */
export interface ShowAnnotationDetail {
    value: string
    index: number
    range: Range
}

/** Рендерер (foliate-paginator / foliate-fxl), создаётся внутри View.open(). */
export interface Renderer extends HTMLElement {
    /** Инжектирует CSS в документ книги; [before, after] — два слоя. */
    setStyles(styles: string | [string, string]): void
    getContents(): Array<{ index: number; doc: Document }>
    /** Прокрутка контейнера на дельту (используется колесом мыши). */
    scrollBy(dx: number, dy: number): void
}

/** История переходов внутри книги (goTo пушит, листание — нет). */
export interface ViewHistory extends EventTarget {
    readonly canGoBack: boolean
    readonly canGoForward: boolean
    back(): void
    forward(): void
    clear(): void
}

export class View extends HTMLElement {
    book: Book
    renderer: Renderer
    history: ViewHistory
    lastLocation: Location | null
    isFixedLayout: boolean
    open(book: Blob | File | string): Promise<void>
    init(options: { lastLocation?: string | null; showTextStart?: boolean }): Promise<void>
    close(): void
    goTo(target: string | number | { fraction: number }): Promise<unknown>
    goToFraction(fraction: number): Promise<void>
    goToTextStart(): Promise<unknown>
    prev(distance?: number): Promise<void>
    next(distance?: number): Promise<void>
    goLeft(): Promise<void>
    goRight(): Promise<void>
    /**
     * Рисует аннотацию (событие draw-annotation) в секции, если она
     * загружена; возвращает {index, label} секции. Повторный вызов с тем же
     * value перерисовывает.
     */
    addAnnotation(annotation: ViewAnnotation, remove?: boolean): Promise<{ index: number; label: string } | undefined>
    deleteAnnotation(annotation: ViewAnnotation): Promise<{ index: number; label: string } | undefined>
    /** Переходит к аннотации и эмитит show-annotation. */
    showAnnotation(annotation: ViewAnnotation): Promise<void>
    /** CFI диапазона в секции index (range опционален — тогда CFI секции). */
    getCFI(index: number, range?: Range | null): string
    /** Разрешает href/CFI/fraction в индекс секции (и якорь). */
    resolveNavigation(target: string | number | { fraction: number }): { index: number } | undefined
    /** Разрешает CFI в индекс секции и функцию-якорь диапазона/узла в документе. */
    resolveCFI(cfi: string): { index: number; anchor: (doc: Document) => Range | Node } | undefined
}

export class ResponseError extends Error {}
export class NotFoundError extends Error {}
export class UnsupportedTypeError extends Error {}

export function makeBook(file: Blob | File | string): Promise<Book>
