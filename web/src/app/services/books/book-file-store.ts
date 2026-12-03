import { Injectable } from '@angular/core';

/**
 * Кэш файлов книг в OPFS (Origin Private File System): читалка открывает
 * книгу без сети и без повторной распаковки архива на сервере. Задел
 * DownloadManager'а M3 — явные загрузки, resume, checksum, `.part → ready`
 * и контроль quota появятся там, этот сервис станет его файловым слоем.
 *
 * Ограничения первой версии: инвалидации нет (fileUuid стабилен, изменение
 * содержимого при живом fileId штатно не происходит); запись при нехватке
 * quota пропускается — кэш опционален и не должен ломать чтение.
 */
@Injectable({ providedIn: 'root' })
export class BookFileStore {
  /** OPFS есть только в secure context современных браузеров; в jsdom его нет. */
  private readonly supported =
    typeof navigator !== 'undefined' && typeof navigator.storage?.getDirectory === 'function';

  private async directory(): Promise<FileSystemDirectoryHandle | null> {
    if (!this.supported) {
      return null;
    }
    try {
      const root = await navigator.storage.getDirectory();
      return await root.getDirectoryHandle('books', { create: true });
    } catch {
      return null;
    }
  }

  /** Имя файла в OPFS: расширение нужно движку для определения формата. */
  private fileName(fileId: string, format: string): string {
    return `${fileId}.${format}`;
  }

  /** Файл из кэша или null (нет в кэше / OPFS недоступен). */
  async get(fileId: string, format: string): Promise<File | null> {
    const dir = await this.directory();
    if (!dir) {
      return null;
    }
    try {
      const handle = await dir.getFileHandle(this.fileName(fileId, format));
      return await handle.getFile();
    } catch {
      return null;
    }
  }

  /** Кладёт файл в кэш; сбои (quota и пр.) игнорируются — кэш опционален. */
  async put(fileId: string, format: string, data: Blob): Promise<void> {
    const dir = await this.directory();
    if (!dir) {
      return;
    }
    try {
      const handle = await dir.getFileHandle(this.fileName(fileId, format), { create: true });
      const writable = await handle.createWritable();
      await writable.write(data);
      await writable.close();
    } catch {
      // Кэш опционален: книга всё равно открыта из сети.
    }
  }

  async delete(fileId: string, format: string): Promise<void> {
    const dir = await this.directory();
    if (!dir) {
      return;
    }
    try {
      await dir.removeEntry(this.fileName(fileId, format));
    } catch {
      // Файла нет — и не нужен.
    }
  }
}
