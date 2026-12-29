import type { catalog_CreateLibraryInput } from '@app/api/generated/models/catalog_CreateLibraryInput';
import type { catalog_Library } from '@app/api/generated/models/catalog_Library';
import type { catalog_UpdateLibraryInput } from '@app/api/generated/models/catalog_UpdateLibraryInput';
import { LIBRARY_KIND_BOOKS, LIBRARY_KIND_COMICS, type LibraryKind } from '@app/services/library-kind';

/**
 * Модель формы источника. Правила полей повторяют валидацию backend
 * (catalog.CreateLibraryInput): catalogPath/coversPath — только для INPX,
 * parserProfile — только для комиксов (comics всегда folder).
 */
export interface LibraryForm {
  name: string;
  kind: LibraryKind;
  sourceType: 'inpx' | 'folder';
  rootPath: string;
  catalogPath: string;
  coversPath: string;
  parserProfile: '' | 'manga' | 'comic' | 'comic_vine';
  enabled: boolean;
}

export function emptyLibraryForm(): LibraryForm {
  return {
    name: '',
    kind: LIBRARY_KIND_BOOKS,
    sourceType: 'inpx',
    rootPath: '',
    catalogPath: '',
    coversPath: '',
    parserProfile: '',
    enabled: true
  };
}

export function libraryFormFrom(library: catalog_Library): LibraryForm {
  return {
    name: library.name ?? '',
    kind: library.kind === LIBRARY_KIND_COMICS ? LIBRARY_KIND_COMICS : LIBRARY_KIND_BOOKS,
    sourceType: library.sourceType === 'folder' ? 'folder' : 'inpx',
    rootPath: library.rootPath ?? '',
    catalogPath: library.catalogPath ?? '',
    coversPath: library.coversPath ?? '',
    parserProfile:
      library.parserProfile === 'manga' || library.parserProfile === 'comic' || library.parserProfile === 'comic_vine'
        ? library.parserProfile
        : '',
    enabled: library.enabled !== false
  };
}

/** Подпись корневого пути зависит от типа библиотеки и типа источника. */
export function rootPathLabelKey(form: LibraryForm): string {
  if (form.kind === LIBRARY_KIND_COMICS) {
    return 'admin.libraries.fieldRootPathComics';
  }
  return form.sourceType === 'inpx' ? 'admin.libraries.fieldRootPath' : 'admin.libraries.fieldRootPathFolder';
}

/** Подсказка под корневым путём: структура папки у INPX, книжной папки и комиксов разная. */
export function rootPathHintKey(form: LibraryForm): string {
  if (form.kind === LIBRARY_KIND_COMICS) {
    return 'admin.libraries.rootPathHintComics';
  }
  return form.sourceType === 'inpx' ? 'admin.libraries.rootPathHintInpx' : 'admin.libraries.rootPathHintFolder';
}

export function canSaveLibrary(form: LibraryForm): boolean {
  if (!form.name.trim() || !form.rootPath.trim()) {
    return false;
  }
  if (form.sourceType === 'inpx' && !form.catalogPath.trim()) {
    return false;
  }
  return form.kind !== LIBRARY_KIND_COMICS || form.parserProfile !== '';
}

export function buildCreateInput(form: LibraryForm): catalog_CreateLibraryInput {
  return {
    name: form.name.trim(),
    kind: form.kind,
    sourceType: form.sourceType,
    rootPath: form.rootPath.trim(),
    catalogPath: form.sourceType === 'inpx' ? form.catalogPath.trim() : undefined,
    coversPath: form.sourceType === 'inpx' && form.coversPath.trim() ? form.coversPath.trim() : undefined,
    parserProfile: form.kind === LIBRARY_KIND_COMICS && form.parserProfile ? form.parserProfile : undefined
  };
}

/** kind/sourceType после создания неизменяемы и в PATCH не отправляются. */
export function buildUpdateInput(form: LibraryForm, id: string): catalog_UpdateLibraryInput {
  return {
    id,
    name: form.name.trim(),
    rootPath: form.rootPath.trim(),
    enabled: form.enabled,
    catalogPath: form.sourceType === 'inpx' ? form.catalogPath.trim() : undefined,
    coversPath: form.sourceType === 'inpx' && form.coversPath.trim() ? form.coversPath.trim() : undefined,
    parserProfile: form.kind === LIBRARY_KIND_COMICS && form.parserProfile ? form.parserProfile : undefined
  };
}
