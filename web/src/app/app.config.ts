import { provideHttpClient, withFetch, withInterceptors } from '@angular/common/http';
import {
  ApplicationConfig,
  isDevMode,
  provideBrowserGlobalErrorListeners,
  provideZonelessChangeDetection
} from '@angular/core';
import { provideRouter } from '@angular/router';

import { provideTransloco } from '@jsverse/transloco';
import {
  ClearOutline,
  CloseOutline,
  ColumnHeightOutline,
  ColumnWidthOutline,
  DeleteOutline,
  DisconnectOutline,
  DownOutline,
  DownloadOutline,
  EditOutline,
  FilterOutline,
  KeyOutline,
  LeftOutline,
  LinkOutline,
  LoadingOutline,
  LogoutOutline,
  MenuOutline,
  MinusOutline,
  PlayCircleOutline,
  PlusOutline,
  QuestionCircleOutline,
  ReloadOutline,
  RightOutline,
  SearchOutline,
  SettingOutline,
  StopOutline,
  SyncOutline,
  TableOutline,
  UpOutline
} from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';
import { en_US, provideNzI18n, ru_RU } from 'ng-zorro-antd/i18n';

import { OpenAPI } from './api/generated';
import { routes } from './app.routes';
import { authInterceptor } from './services/auth/auth.interceptor';
import { AVAILABLE_LANGUAGES, detectLanguage } from './services/i18n/language.service';
import { TranslocoHttpLoader } from './services/i18n/transloco-loader';
import { timeoutInterceptor } from './services/timeout.interceptor';

// Сгенерированный клиент ходит на тот же origin, что и SPA: так работают
// cookie-сессии, dev-proxy и раздача UI из Go-бинарника без CORS.
OpenAPI.BASE = '';

const APP_ICONS = [
  ClearOutline,
  CloseOutline,
  ColumnHeightOutline,
  ColumnWidthOutline,
  DeleteOutline,
  DisconnectOutline,
  DownOutline,
  DownloadOutline,
  EditOutline,
  FilterOutline,
  KeyOutline,
  LeftOutline,
  LinkOutline,
  LoadingOutline,
  LogoutOutline,
  MenuOutline,
  MinusOutline,
  PlayCircleOutline,
  PlusOutline,
  QuestionCircleOutline,
  ReloadOutline,
  RightOutline,
  SearchOutline,
  SettingOutline,
  StopOutline,
  SyncOutline,
  TableOutline,
  UpOutline
];

const initialLanguage = detectLanguage();

export const appConfig: ApplicationConfig = {
  providers: [
    provideBrowserGlobalErrorListeners(),
    provideZonelessChangeDetection(),
    provideHttpClient(withFetch(), withInterceptors([timeoutInterceptor, authInterceptor])),
    provideRouter(routes),
    provideNzIcons(APP_ICONS),
    provideNzI18n(initialLanguage === 'en' ? en_US : ru_RU),
    provideTransloco({
      config: {
        availableLangs: AVAILABLE_LANGUAGES.map((lang) => lang.code),
        defaultLang: initialLanguage,
        fallbackLang: 'ru',
        reRenderOnLangChange: true,
        prodMode: !isDevMode()
      },
      loader: TranslocoHttpLoader
    })
  ]
};
