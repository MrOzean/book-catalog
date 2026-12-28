import { ChangeDetectionStrategy, Component, inject, signal, viewChild } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute } from '@angular/router';

import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzCardComponent } from 'ng-zorro-antd/card';
import { NzCheckboxComponent } from 'ng-zorro-antd/checkbox';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzInputDirective } from 'ng-zorro-antd/input';
import { NzMessageService } from 'ng-zorro-antd/message';
import { NzModalModule } from 'ng-zorro-antd/modal';
import { NzOptionComponent, NzSelectComponent } from 'ng-zorro-antd/select';
import { NzQRCodeComponent } from 'ng-zorro-antd/qr-code';
import { NzTagComponent } from 'ng-zorro-antd/tag';

import { ApiError } from '@app/api/generated/core/ApiError';
import type { users_Identity } from '@app/api/generated/models/users_Identity';
import type { users_KOSyncCredential } from '@app/api/generated/models/users_KOSyncCredential';
import type { users_OPDSCredential } from '@app/api/generated/models/users_OPDSCredential';
import type { users_User } from '@app/api/generated/models/users_User';
import { AuthService } from '@app/api/generated/services/AuthService';
import { AuthStore } from '@app/services/auth/auth-store';
import { ConfirmationMode, ConfirmationPrefs } from '@app/services/confirmation-prefs';
import { DensityService } from '@app/services/density.service';
import { BcDatePipe } from '@app/services/i18n/date.pipe';
import { LanguageCode, LanguageService } from '@app/services/i18n/language.service';
import {
  ViewStateArea,
  ViewStateMode,
  ViewStateService
} from '@app/services/navigation/view-state.service';
import { UserSettingsService } from '@app/services/settings/user-settings.service';
import { CustomThemeColors, ThemeName, ThemeService } from '@app/services/theme.service';
import { CatalogPrefs } from '@app/modules/catalog/catalog-prefs';
import { ComicsPrefs, type ComicsCardLayout } from '@app/modules/comics/comics-prefs';
import { ReadingPrefs } from '@app/modules/reading/reading-prefs';
import { StoragePolicyService } from '@app/services/books/storage-policy';
import { ColorInput } from '@app/ui/color-input/color-input';
import { Confirm } from '@app/ui/confirm/confirm';
import { Input } from '@app/ui/input/input';
import { PasswordInput } from '@app/ui/password-input/password-input';
import { RadioGroup } from '@app/ui/radio-group/radio-group';
import { Select } from '@app/ui/select/select';
import { copyToClipboard, generateOPDSPassphrase, generateOPDSPassword } from '../../opds';

/** Личный профиль: учётная запись, способы входа (пароль и OIDC-привязки). */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-profile',
  imports: [
    BcDatePipe,
    FormsModule,
    TranslocoPipe,
    NzAlertComponent,
    NzButtonComponent,
    NzCardComponent,
    NzCheckboxComponent,
    NzIconDirective,
    NzInputDirective,
    NzModalModule,
    NzOptionComponent,
    NzSelectComponent,
    NzQRCodeComponent,
    NzTagComponent,
    ColorInput,
    Confirm,
    Input,
    PasswordInput,
    RadioGroup,
    Select
  ],
  templateUrl: './profile.html',
  styleUrl: './profile.scss'
})
export class ProfilePage {
  private readonly authService = inject(AuthService);
  private readonly authStore = inject(AuthStore);
  private readonly message = inject(NzMessageService);
  private readonly transloco = inject(TranslocoService);
  private readonly route = inject(ActivatedRoute);

  protected readonly user = this.authStore.user;
  protected readonly isOpenMode = this.authStore.isOpenMode;

  /** Настройки вида (localStorage, per-device) — секция «Интерфейс». */
  protected readonly catalogPrefs = inject(CatalogPrefs);
  protected readonly comicsPrefs = inject(ComicsPrefs);
  protected readonly readingPrefs = inject(ReadingPrefs);
  /** Политика хранения файлов на устройстве (per-device). */
  protected readonly storagePolicy = inject(StoragePolicyService);
  protected readonly language = inject(LanguageService);
  protected readonly theme = inject(ThemeService);
  protected readonly density = inject(DensityService);
  protected readonly confirmationPrefs = inject(ConfirmationPrefs);
  protected readonly viewState = inject(ViewStateService);
  private readonly userSettings = inject(UserSettingsService);

  /** Поля пользовательской темы: ключ → подпись. */
  protected readonly customThemeFields: ReadonlyArray<{ key: keyof CustomThemeColors; labelKey: string }> = [
    { key: 'background', labelKey: 'theme.customBackground' },
    { key: 'surface', labelKey: 'theme.customSurface' },
    { key: 'text', labelKey: 'theme.customText' },
    { key: 'accent', labelKey: 'theme.customAccent' }
  ];

  protected displayName = '';
  protected readonly nameSaving = signal(false);
  protected readonly nameError = signal('');

  protected currentPassword = '';
  protected newPassword = '';
  protected confirmPassword = '';
  protected readonly passwordSaving = signal(false);
  protected readonly passwordError = signal('');

  /** Кнопку привязки показываем, только когда OIDC настроен на сервере. */
  protected readonly oidcEnabled = signal(false);
  /** Маркер результата link-flow (?linked=1 / ?error=oidc_link*). */
  protected readonly linkNotice = signal<'linked' | 'error' | 'taken' | ''>('');

  /** OPDS включён на сервере и его именованные пароли. */
  protected readonly opdsEnabled = signal(false);
  protected readonly opdsPolicy = signal('standard');
  protected readonly opdsCredentials = signal<users_OPDSCredential[]>([]);
  protected opdsName = '';
  protected opdsPassword = '';
  protected readonly opdsSaving = signal(false);
  protected readonly opdsError = signal('');
  protected readonly opdsVersions = ['v1', 'v2'] as const;
  /** Версия OPDS, чей QR-код открыт в модалке (null — модалка закрыта). */
  protected readonly opdsQrVersion = signal<'v1' | 'v2' | null>(null);
  private readonly opdsPasswordInput = viewChild<PasswordInput>('opdsPasswordInput');

  /** KOSync (KOReader) включён на сервере и пароли устройств. */
  protected readonly kosyncEnabled = signal(false);
  protected readonly kosyncPolicy = signal('standard');
  protected readonly kosyncCredentials = signal<users_KOSyncCredential[]>([]);
  protected kosyncName = '';
  protected kosyncPassword = '';
  protected readonly kosyncSaving = signal(false);
  protected readonly kosyncError = signal('');
  private readonly kosyncPasswordInput = viewChild<PasswordInput>('kosyncPasswordInput');

  constructor() {
    this.displayName = this.user()?.displayName ?? '';
    this.authService.getApiV1AuthMethods().subscribe({
      next: (methods) => {
        this.oidcEnabled.set(methods.oidc === true);
        this.opdsEnabled.set(methods.opds === true);
        this.opdsPolicy.set(methods.opdsPasswordPolicy || 'standard');
        this.kosyncEnabled.set(methods.kosync === true);
        this.kosyncPolicy.set(methods.kosyncPasswordPolicy || 'standard');
        if (this.user() && this.user()!.id !== '00000000-0000-0000-0000-000000000000') {
          if (methods.opds === true) {
            this.loadOPDSCredentials();
          }
          if (methods.kosync === true) {
            this.loadKOSyncCredentials();
          }
        }
      },
      error: () => {
        // Не узнали — кнопку привязки оставляем скрытой.
      }
    });
    // OIDC link-flow возвращает браузер сюда с маркером результата.
    const params = this.route.snapshot.queryParamMap;
    if (params.get('linked') === '1') {
      this.linkNotice.set('linked');
    } else if (params.get('error') === 'oidc_link_taken') {
      this.linkNotice.set('taken');
    } else if (params.get('error') === 'oidc_link') {
      this.linkNotice.set('error');
    }
  }

  protected saveName(): void {
    if (this.nameSaving()) {
      return;
    }
    this.nameSaving.set(true);
    this.nameError.set('');
    this.authService
      .patchApiV1Profile({ request: { displayName: this.displayName.trim() } })
      .subscribe({
        next: (updated) => {
          this.nameSaving.set(false);
          this.authStore.applyUser(updated);
          this.displayName = updated.displayName ?? '';
          this.message.success(this.transloco.translate('profile.nameSaved'));
        },
        error: () => {
          this.nameSaving.set(false);
          this.nameError.set(this.transloco.translate('profile.nameFailed'));
        }
      });
  }

  /** Язык: мгновенно локально, авторизованному — фоном в профиль на сервере. */
  protected onLanguageChange(lang: string): void {
    this.language.setLanguage(lang as LanguageCode);
    void this.userSettings.saveUiLanguage(lang);
  }

  protected onThemeChange(name: string): void {
    this.theme.set(name as ThemeName);
  }

  /** Плотность таблиц — радиогруппа «Обычная/Компактная». */
  protected onDensityChange(value: string): void {
    this.density.set(value === 'compact' ? 'compact' : 'comfortable');
  }

  /** Режим подтверждений деструктивных действий (per-device). */
  protected onConfirmationModeChange(value: string): void {
    this.confirmationPrefs.setMode(value as ConfirmationMode);
  }

  /** Вид ленты каталога: радиогруппа мапится на boolean-предпочтение. */
  protected onCatalogFeedChange(value: string): void {
    this.catalogPrefs.setInfiniteScroll(value === 'infinite');
  }

  /** Вид карточек каталога: сетка/список. */
  protected onCatalogViewChange(value: string): void {
    this.catalogPrefs.setListView(value === 'list');
  }

  /** Вид ленты каталога комиксов. */
  protected onComicsFeedChange(value: string): void {
    this.comicsPrefs.setInfiniteScroll(value === 'infinite');
  }

  /** Вид карточек каталога комиксов: сетка/список/компактный. */
  protected onComicsViewChange(value: string): void {
    const layout: ComicsCardLayout = value === 'list' || value === 'compact' ? value : 'grid';
    this.comicsPrefs.setCardLayout(layout);
  }

  /** Режим сохранения поиска/фильтров/позиции для выбранной области. */
  protected onViewStateModeChange(area: ViewStateArea, value: string): void {
    this.viewState.setMode(area, value as ViewStateMode);
  }

  /** Вид ленты «Моего чтения». */
  protected onReadingFeedChange(value: string): void {
    this.readingPrefs.setInfiniteScroll(value === 'infinite');
  }

  /** Вид выдачи умных списков: компактный список/сетка. */
  protected onSmartListsViewChange(value: string): void {
    this.readingPrefs.setSmartListsView(value === 'grid' ? 'grid' : 'list');
  }

  /** Числовые поля политики: пустое/невалидное значение → 0 (без лимита). */
  protected onPolicyNumberChange(key: 'autoCacheLimitBooksMb' | 'autoCacheLimitComicsMb' | 'preloadMaxSizeMb' | 'evictionGraceDays', raw: string | number): void {
    const parsed = typeof raw === 'number' ? raw : Number(raw);
    this.storagePolicy.update({ [key]: Number.isFinite(parsed) && parsed > 0 ? Math.floor(parsed) : 0 });
  }

  /** Цвет своей темы: применяется сразу, хранится локально. */
  protected onCustomColor(key: keyof CustomThemeColors, value: string): void {
    this.theme.setCustom({ ...this.theme.custom(), [key]: value });
  }

  /** Имя провайдера для тега — hostname issuer'а (https://idp.local → idp.local). */
  protected issuerName(issuer: string): string {
    try {
      return new URL(issuer).hostname || issuer;
    } catch {
      return issuer;
    }
  }

  /** Последний способ входа отвязать нельзя: нужен пароль или вторая привязка. */
  protected canUnlink(current: users_User): boolean {
    return current.hasPassword === true || (current.identities?.length ?? 0) > 1;
  }

  /** Привязка OIDC — серверный редирект-флоу, уходим полной навигацией. */
  protected linkOidc(): void {
    window.location.href = '/api/v1/auth/oidc/link';
  }

  protected unlink(identity: users_Identity): void {
    if (!identity.issuer || !identity.subject) {
      return;
    }
    this.authService
      .postApiV1ProfileOidcUnlink({
        request: { issuer: identity.issuer, subject: identity.subject }
      })
      .subscribe({
        next: async () => {
          this.message.success(this.transloco.translate('profile.unlinked'));
          await this.authStore.load();
        },
        error: () => {
          this.message.error(this.transloco.translate('profile.unlinkFailed'));
        }
      });
  }

  protected passwordsMatch(): boolean {
    return this.newPassword === this.confirmPassword;
  }

  protected canChangePassword(current: users_User): boolean {
    // Первый пароль (OIDC-only) задаётся без текущего: сессия уже
    // подтвердила личность.
    const currentOk = current.hasPassword === true ? this.currentPassword.length > 0 : true;
    return currentOk && this.newPassword.length >= 8 && this.passwordsMatch();
  }

  protected changePassword(): void {
    const current = this.user();
    if (!current || !this.canChangePassword(current) || this.passwordSaving()) {
      return;
    }
    this.passwordSaving.set(true);
    this.passwordError.set('');
    this.authService
      .postApiV1ProfilePassword({
        request: { currentPassword: this.currentPassword, newPassword: this.newPassword }
      })
      .subscribe({
        next: async () => {
          this.passwordSaving.set(false);
          this.currentPassword = '';
          this.newPassword = '';
          this.confirmPassword = '';
          this.message.success(this.transloco.translate('profile.passwordChanged'));
          // hasPassword изменился — обновляем профиль в store.
          await this.authStore.load();
        },
        error: (err: unknown) => {
          this.passwordSaving.set(false);
          this.passwordError.set(this.describePasswordError(err));
        }
      });
  }

  /** Адрес OPDS-каталога текущего сервера для подключения клиента. */
  protected opdsAddress(version: 'v1' | 'v2' = 'v1'): string {
    const url = new URL(version === 'v2' ? '/opds/v2/' : '/opds/', window.location.origin);
    // Thorium Reader отклоняет localhost без TLD при проверке URL — для
    // локального сервера (bind 127.0.0.1) показываем рабочий 127.0.0.1.
    if (url.hostname === 'localhost') {
      url.hostname = '127.0.0.1';
    }
    return url.toString();
  }

  protected openOPDSQr(version: 'v1' | 'v2'): void {
    this.opdsQrVersion.set(version);
  }

  protected closeOPDSQr(): void {
    this.opdsQrVersion.set(null);
  }

  protected async copyOPDSAddress(version: 'v1' | 'v2'): Promise<void> {
    const copied = await copyToClipboard(this.opdsAddress(version));
    if (copied) {
      this.message.success(this.transloco.translate('common.copied'));
    } else {
      this.message.error(this.transloco.translate('common.copyFailed'));
    }
  }

  /** Генерирует пароль под серверную политику, вставляет в поле и показывает его. */
  protected generateOPDSPassword(): void {
    this.opdsPassword = generateOPDSPassword(this.opdsPolicy());
    this.opdsError.set('');
    this.opdsPasswordInput()?.show();
  }

  /** Генерирует фразу из 7 слов (в strict — Capitalized + цифра) и показывает её. */
  protected generateOPDSPassphrase(): void {
    this.opdsPassword = generateOPDSPassphrase(this.opdsPolicy());
    this.opdsError.set('');
    this.opdsPasswordInput()?.show();
  }

  protected opdsPolicyHintKey(): string {
    switch (this.opdsPolicy()) {
      case 'strict':
        return 'profile.opdsPolicyStrictHint';
      case 'off':
        return 'profile.opdsPolicyOffHint';
      default:
        return 'profile.opdsPolicyHint';
    }
  }

  private loadOPDSCredentials(): void {
    this.authService.getApiV1ProfileOpdsCredentials().subscribe({
      next: (response) => {
        const items = (response as { items?: users_OPDSCredential[] }).items ?? [];
        this.opdsCredentials.set(items);
      },
      error: () => {
        this.opdsCredentials.set([]);
      }
    });
  }

  protected createOPDSCredential(): void {
    const name = this.opdsName.trim();
    if (!name || !this.opdsPassword || this.opdsSaving()) {
      return;
    }
    this.opdsSaving.set(true);
    this.opdsError.set('');
    this.authService
      .postApiV1ProfileOpdsCredentials({ request: { name, password: this.opdsPassword } })
      .subscribe({
        next: (credential) => {
          this.opdsSaving.set(false);
          this.opdsName = '';
          this.opdsPassword = '';
          this.opdsCredentials.update((items) => [...items, credential]);
          this.message.success(this.transloco.translate('profile.opdsCreated'));
        },
        error: (err: unknown) => {
          this.opdsSaving.set(false);
          this.opdsError.set(this.describeOPDSError(err));
        }
      });
  }

  protected revokeOPDSCredential(credential: users_OPDSCredential): void {
    if (!credential.id) {
      return;
    }
    this.authService
      .postApiV1ProfileOpdsCredentialsDelete({ request: { credentialId: credential.id } })
      .subscribe({
        next: () => {
          this.opdsCredentials.update((items) => items.filter((item) => item.id !== credential.id));
          this.message.success(this.transloco.translate('profile.opdsRevoked'));
        },
        error: () => {
          this.message.error(this.transloco.translate('profile.opdsRevokeFailed'));
        }
      });
  }

  private describeOPDSError(err: unknown): string {
    if (err instanceof ApiError) {
      const message = (err.body as { error?: string } | undefined)?.error ?? '';
      if (message.includes('already taken') || message.includes('too many')) {
        return message;
      }
      if (message.includes('OPDS password') || message.includes('credential name')) {
        return message;
      }
    }
    return this.transloco.translate('profile.opdsCreateFailed');
  }

  /** Адрес сервера KOSync без завершающего слэша (KOReader сам допишет пути). */
  protected kosyncAddress(): string {
    const url = new URL('/kosync', window.location.origin);
    if (url.hostname === 'localhost') {
      url.hostname = '127.0.0.1';
    }
    return url.toString().replace(/\/$/, '');
  }

  protected async copyKOSyncAddress(): Promise<void> {
    const copied = await copyToClipboard(this.kosyncAddress());
    if (copied) {
      this.message.success(this.transloco.translate('common.copied'));
    } else {
      this.message.error(this.transloco.translate('common.copyFailed'));
    }
  }

  protected generateKOSyncPassword(): void {
    this.kosyncPassword = generateOPDSPassword(this.kosyncPolicy());
    this.kosyncError.set('');
    this.kosyncPasswordInput()?.show();
  }

  protected generateKOSyncPassphrase(): void {
    this.kosyncPassword = generateOPDSPassphrase(this.kosyncPolicy());
    this.kosyncError.set('');
    this.kosyncPasswordInput()?.show();
  }

  protected kosyncPolicyHintKey(): string {
    switch (this.kosyncPolicy()) {
      case 'strict':
        return 'profile.opdsPolicyStrictHint';
      case 'off':
        return 'profile.kosyncPolicyOffHint';
      default:
        return 'profile.opdsPolicyHint';
    }
  }

  private loadKOSyncCredentials(): void {
    this.authService.getApiV1ProfileKosyncCredentials().subscribe({
      next: (response) => {
        this.kosyncCredentials.set(response['items'] ?? []);
      },
      error: () => {
        this.kosyncCredentials.set([]);
      }
    });
  }

  protected createKOSyncCredential(): void {
    const name = this.kosyncName.trim();
    if (!name || !this.kosyncPassword || this.kosyncSaving()) {
      return;
    }
    this.kosyncSaving.set(true);
    this.kosyncError.set('');
    this.authService
      .postApiV1ProfileKosyncCredentials({ request: { name, password: this.kosyncPassword } })
      .subscribe({
        next: (credential) => {
          this.kosyncSaving.set(false);
          this.kosyncName = '';
          this.kosyncPassword = '';
          this.kosyncCredentials.update((items) => [...items, credential]);
          this.message.success(this.transloco.translate('profile.kosyncCreated'));
        },
        error: (err: unknown) => {
          this.kosyncSaving.set(false);
          this.kosyncError.set(this.describeKOSyncError(err));
        }
      });
  }

  protected revokeKOSyncCredential(credential: users_KOSyncCredential): void {
    if (!credential.id) {
      return;
    }
    this.authService
      .postApiV1ProfileKosyncCredentialsDelete({ request: { credentialId: credential.id } })
      .subscribe({
        next: () => {
          this.kosyncCredentials.update((items) => items.filter((item) => item.id !== credential.id));
          this.message.success(this.transloco.translate('profile.kosyncRevoked'));
        },
        error: () => {
          this.message.error(this.transloco.translate('profile.kosyncRevokeFailed'));
        }
      });
  }

  private describeKOSyncError(err: unknown): string {
    if (err instanceof ApiError) {
      const message = (err.body as { error?: string } | undefined)?.error ?? '';
      if (message.includes('already taken') || message.includes('too many')) {
        return message;
      }
      if (message.includes('KOSync password') || message.includes('credential name')) {
        return message;
      }
    }
    return this.transloco.translate('profile.kosyncCreateFailed');
  }

  /** Серверные 400 различаем по тексту ошибки и переводим на язык UI. */
  private describePasswordError(err: unknown): string {
    if (err instanceof ApiError) {
      const message = (err.body as { error?: string } | undefined)?.error ?? '';
      if (message.includes('current password')) {
        return this.transloco.translate('profile.errorCurrentPassword');
      }
      if (message.includes('at least 8')) {
        return this.transloco.translate('profile.errorWeakPassword');
      }
    }
    return this.transloco.translate('profile.passwordFailed');
  }
}
