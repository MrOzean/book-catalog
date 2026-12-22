import { registerLocaleData } from '@angular/common';
import { provideHttpClient, withFetch, withInterceptors } from '@angular/common/http';
import localeEn from '@angular/common/locales/en';
import localeRu from '@angular/common/locales/ru';
import {
  ApplicationConfig,
  ErrorHandler,
  inject,
  isDevMode,
  LOCALE_ID,
  provideAppInitializer,
  provideBrowserGlobalErrorListeners,
  provideZonelessChangeDetection
} from '@angular/core';
import { provideRouter } from '@angular/router';
import { provideServiceWorker } from '@angular/service-worker';

import { provideTransloco } from '@jsverse/transloco';
import {
  AppstoreOutline,
  BankOutline,
  CaretDownOutline,
  CaretUpOutline,
  CheckCircleFill,
  CheckOutline,
  ClearOutline,
  CloseCircleFill,
  CloseOutline,
  ColumnHeightOutline,
  ColumnWidthOutline,
  CopyOutline,
  DeleteOutline,
  DisconnectOutline,
  DoubleLeftOutline,
  DoubleRightOutline,
  DownOutline,
  DownloadOutline,
  EditOutline,
  EllipsisOutline,
  ExclamationCircleFill,
  EyeInvisibleOutline,
  EyeOutline,
  FilterOutline,
  FlagFill,
  FlagOutline,
  FolderOpenOutline,
  HighlightOutline,
  InfoCircleFill,
  KeyOutline,
  LeftOutline,
  LinkOutline,
  LoadingOutline,
  LogoutOutline,
  MenuOutline,
  MinusOutline,
  PlayCircleOutline,
  PlusOutline,
  QrcodeOutline,
  QuestionCircleOutline,
  ReadOutline,
  ReloadOutline,
  RightOutline,
  SearchOutline,
  SettingOutline,
  SortAscendingOutline,
  StopOutline,
  SyncOutline,
  TableOutline,
  UpOutline,
  UserOutline,
  WarningFill,
  ZoomInOutline
} from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';
import { en_US, provideNzI18n, ru_RU } from 'ng-zorro-antd/i18n';

import { OpenAPI } from './api/generated';
import { routes } from './app.routes';
import { authInterceptor } from './services/auth/auth.interceptor';
import { CacheGc } from './services/books/cache-gc.service';
import { AppErrorHandler } from './services/error-handler';
import { AVAILABLE_LANGUAGES, detectLanguage } from './services/i18n/language.service';
import { TranslocoHttpLoader } from './services/i18n/transloco-loader';
import { timeoutInterceptor } from './services/timeout.interceptor';

// Сгенерированный клиент ходит на тот же origin, что и SPA: так работают
// cookie-сессии, dev-proxy и раздача UI из Go-бинарника без CORS.
OpenAPI.BASE = '';

// CloseCircleFill/WarningFill нужны nz-result (статусы error/warning читалки),
// FlagFill — активной закладке читалки. InfoCircleFill/CheckCircleFill/
// ExclamationCircleFill/EllipsisOutline/CaretDownOutline/CheckOutline и др. —
// внутренние иконки nz-alert/nz-popconfirm/nz-tabs/nz-select/nz-pagination:
// без регистрации здесь zorro тянет их svg по HTTP и они пропадают офлайн.
const APP_ICONS = [
  AppstoreOutline,
  BankOutline,
  CaretDownOutline,
  CaretUpOutline,
  CheckCircleFill,
  CheckOutline,
  ClearOutline,
  CloseCircleFill,
  CloseOutline,
  ColumnHeightOutline,
  ColumnWidthOutline,
  CopyOutline,
  DeleteOutline,
  DisconnectOutline,
  DoubleLeftOutline,
  DoubleRightOutline,
  DownOutline,
  DownloadOutline,
  EditOutline,
  EllipsisOutline,
  ExclamationCircleFill,
  EyeInvisibleOutline,
  EyeOutline,
  FilterOutline,
  FlagFill,
  FlagOutline,
  FolderOpenOutline,
  HighlightOutline,
  InfoCircleFill,
  KeyOutline,
  LeftOutline,
  LinkOutline,
  LoadingOutline,
  LogoutOutline,
  MenuOutline,
  MinusOutline,
  PlayCircleOutline,
  PlusOutline,
  QrcodeOutline,
  QuestionCircleOutline,
  ReadOutline,
  ReloadOutline,
  RightOutline,
  SearchOutline,
  SettingOutline,
  SortAscendingOutline,
  StopOutline,
  SyncOutline,
  TableOutline,
  UpOutline,
  UserOutline,
  WarningFill,
  ZoomInOutline
];

const initialLanguage = detectLanguage();

registerLocaleData(localeRu);
registerLocaleData(localeEn);

export const appConfig: ApplicationConfig = {
  providers: [
    { provide: LOCALE_ID, useValue: initialLanguage },
    provideBrowserGlobalErrorListeners(),
    // Гасит безобидный спам «ResizeObserver loop» от пагинатора читалки.
    { provide: ErrorHandler, useClass: AppErrorHandler },
    provideZonelessChangeDetection(),
    // CacheGc должен существовать с запуска: его конструктор вешает хук
    // вытеснения авто-кэша на DownloadManager.
    provideAppInitializer(() => {
      inject(CacheGc);
    }),
    provideHttpClient(withFetch(), withInterceptors([timeoutInterceptor, authInterceptor])),
    provideRouter(routes),
    // PWA (M3): кэширует app shell и обложки; книги скачивает только
    // DownloadManager по явному действию пользователя.
    provideServiceWorker('ngsw-worker.js', {
      enabled: !isDevMode(),
      registrationStrategy: 'registerWhenStable:30000'
    }),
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
