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
    sections: Array<{ linear?: string; createDocument?: () => Promise<Document> }>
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
}

export class ResponseError extends Error {}
export class NotFoundError extends Error {}
export class UnsupportedTypeError extends Error {}

export function makeBook(file: Blob | File | string): Promise<Book>
