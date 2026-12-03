// ЗАГЛУШКА Book Catalog: оригинальный pdf.js foliate-js импортирует
// ./vendor/pdfjs/pdf.mjs (pdfjs-dist, ~12 МБ). PDF — отдельный пункт M2
// (читалка на PDF.js), поэтому движок не вендорим. view.js динамически
// импортирует этот модуль для PDF-файлов; при появлении PDF-читалки
// восстановить оригинальный файл и завезти vendor/pdfjs (см. VENDORED.md).
export const makePDF = async () => {
    throw new Error('PDF is not supported yet')
}
