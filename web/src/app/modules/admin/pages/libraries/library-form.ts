import type { catalog_CreateLibraryInput } from '@app/api/generated/models/catalog_CreateLibraryInput';
import type { catalog_Library } from '@app/api/generated/models/catalog_Library';
import type { catalog_UpdateLibraryInput } from '@app/api/generated/models/catalog_UpdateLibraryInput';

/**
 * Модель формы источника. Правила полей повторяют валидацию backend
 * (catalog.CreateLibraryInput): catalogPath/coversPath — только для INPX,
 * parserProfile — только для комиксов (comics всегда folder).
 */
export interface LibraryForm {
  name: string;
  kind: 'books' | 'comics';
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
    kind: 'books',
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
    kind: library.kind === 'comics' ? 'comics' : 'books',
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

export function canSaveLibrary(form: LibraryForm): boolean {
  if (!form.name.trim() || !form.rootPath.trim()) {
    return false;
  }
  if (form.sourceType === 'inpx' && !form.catalogPath.trim()) {
    return false;
  }
  return form.kind !== 'comics' || form.parserProfile !== '';
}

export function buildCreateInput(form: LibraryForm): catalog_CreateLibraryInput {
  return {
    name: form.name.trim(),
    kind: form.kind,
    sourceType: form.sourceType,
    rootPath: form.rootPath.trim(),
    catalogPath: form.sourceType === 'inpx' ? form.catalogPath.trim() : undefined,
    coversPath: form.sourceType === 'inpx' && form.coversPath.trim() ? form.coversPath.trim() : undefined,
    parserProfile: form.kind === 'comics' && form.parserProfile ? form.parserProfile : undefined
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
    parserProfile: form.kind === 'comics' && form.parserProfile ? form.parserProfile : undefined
  };
}
