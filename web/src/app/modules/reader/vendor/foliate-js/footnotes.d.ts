/**
 * Декларация типов для вендоренного footnotes.js (апстрим типов не поставляет).
 * Описано используемое Book Catalog подмножество; см. VENDORED.md.
 */
import type { Book, View } from './view'

/** detail события 'render': попап-вью с извлечённым фрагментом сноски. */
export interface FootnoteRenderDetail {
    /** Отдельный <foliate-view> с содержимым сноски (уже открыт и отрендерен). */
    view: View
    /** Исходный href ссылки-сноски (для кнопки «перейти к сноске»). */
    href: string
    /** Тип по EPUB-семантике: footnote/endnote/note/biblioentry/definition/… */
    type: string | null
    /** Цель — скрытый aside: переход к ней бессмысленен, кнопку «go» прячем. */
    hidden: boolean
    target: unknown
}

export class FootnoteHandler extends EventTarget {
    /** Эвристика «похоже на сноску» для ссылок без явной EPUB-семантики. */
    detectFootnotes: boolean
    /**
     * Обработать клик по ссылке (событие 'link' foliate-view). Возвращает
     * Promise, если ссылка распознана как сноска (навигация при этом
     * подавлена через preventDefault), иначе undefined. reject — сноску
     * не удалось извлечь: вызывающий код делает обычный goTo.
     */
    handle(book: Book, event: CustomEvent<{ a: Element; href: string }>): Promise<void> | undefined
}
