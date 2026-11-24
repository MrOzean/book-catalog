import { Injectable } from '@angular/core';
import { Observable, from } from 'rxjs';

import type { TranslocoLoader, Translation } from '@jsverse/transloco';

/** Загружает словари из /i18n/<lang>.json (файлы из public/, отдаются тем же origin). */
@Injectable({ providedIn: 'root' })
export class TranslocoHttpLoader implements TranslocoLoader {
  getTranslation(lang: string): Observable<Translation> {
    return from(
      fetch(`/i18n/${lang}.json`).then((response) => {
        if (!response.ok) {
          throw new Error(`Failed to load translation "${lang}": ${response.status}`);
        }
        return response.json() as Promise<Translation>;
      })
    );
  }
}
