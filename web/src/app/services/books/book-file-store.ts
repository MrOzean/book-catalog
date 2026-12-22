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

  private partName(fileId: string, format: string): string {
    return `${fileId}.${format}.part`;
  }

  /** Размер незавершённой загрузки (.part) — для resume через Range. */
  async partSize(fileId: string, format: string): Promise<number> {
    const dir = await this.directory();
    if (!dir) {
      return 0;
    }
    try {
      const handle = await dir.getFileHandle(this.partName(fileId, format));
      return (await handle.getFile()).size;
    } catch {
      return 0;
    }
  }

  /**
   * Открывает поток записи в .part. keepExisting=true — дозапись после
   * существующих байтов (resume); false — перезапись с нуля.
   */
  async openPart(
    fileId: string,
    format: string,
    keepExisting: boolean
  ): Promise<FileSystemWritableFileStream | null> {
    const dir = await this.directory();
    if (!dir) {
      return null;
    }
    try {
      const handle = await dir.getFileHandle(this.partName(fileId, format), { create: true });
      const existing = keepExisting ? (await handle.getFile()).size : 0;
      const writable = await handle.createWritable({ keepExistingData: keepExisting });
      if (keepExisting && existing > 0) {
        await writable.seek(existing);
      } else {
        await writable.truncate(0);
      }
      return writable;
    } catch {
      return null;
    }
  }

  /** Атомарно (насколько позволяет OPFS) переводит .part в готовый файл книги. */
  async promotePart(fileId: string, format: string): Promise<boolean> {
    const dir = await this.directory();
    if (!dir) {
      return false;
    }
    try {
      const partHandle = await dir.getFileHandle(this.partName(fileId, format));
      const movable = partHandle as FileSystemFileHandle & { move?: (name: string) => Promise<void> };
      if (typeof movable.move === 'function') {
        await movable.move(this.fileName(fileId, format));
        return true;
      }
      const data = await partHandle.getFile();
      const finalHandle = await dir.getFileHandle(this.fileName(fileId, format), { create: true });
      const writable = await finalHandle.createWritable();
      await writable.write(data);
      await writable.close();
      await dir.removeEntry(this.partName(fileId, format));
      return true;
    } catch {
      return false;
    }
  }

  async deletePart(fileId: string, format: string): Promise<void> {
    const dir = await this.directory();
    if (!dir) {
      return;
    }
    try {
      await dir.removeEntry(this.partName(fileId, format));
    } catch {
      // Частичного файла нет.
    }
  }

  /** Проверяет наличие готового файла в OPFS без чтения его содержимого. */
  async has(fileId: string, format: string): Promise<boolean> {
    const dir = await this.directory();
    if (!dir) {
      return false;
    }
    try {
      const handle = await dir.getFileHandle(this.fileName(fileId, format));
      const file = await handle.getFile();
      return file.size > 0;
    } catch {
      return false;
    }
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

  /** Перечисляет готовые файлы кэша с размерами (сводка «На устройстве»,
   * поиск «сирот» — файлов без манифеста). Незавершённые .part не считает. */
  async list(): Promise<Array<{ fileId: string; format: string; size: number }>> {
    const dir = await this.directory();
    if (!dir) {
      return [];
    }
    const result: Array<{ fileId: string; format: string; size: number }> = [];
    try {
      for await (const [name, handle] of dir.entries()) {
        if (handle.kind !== 'file' || name.endsWith('.part')) {
          continue;
        }
        const dot = name.indexOf('.');
        if (dot <= 0) {
          continue;
        }
        const file = await (handle as FileSystemFileHandle).getFile();
        result.push({ fileId: name.slice(0, dot), format: name.slice(dot + 1), size: file.size });
      }
    } catch {
      // Перечисление не гарантировано — сводка покажет только манифесты.
    }
    return result;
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
