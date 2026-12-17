import { ChangeDetectionStrategy, Component, inject, signal } from '@angular/core';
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
import { NzOptionComponent, NzSelectComponent } from 'ng-zorro-antd/select';
import { NzTagComponent } from 'ng-zorro-antd/tag';

import { ApiError } from '@app/api/generated/core/ApiError';
import type { users_Identity } from '@app/api/generated/models/users_Identity';
import type { users_User } from '@app/api/generated/models/users_User';
import { AuthService } from '@app/api/generated/services/AuthService';
import { AuthStore } from '@app/services/auth/auth-store';
import { ConfirmationMode, ConfirmationPrefs } from '@app/services/confirmation-prefs';
import { DensityService } from '@app/services/density.service';
import { LanguageCode, LanguageService } from '@app/services/i18n/language.service';
import {
  ViewStateArea,
  ViewStateMode,
  ViewStateService
} from '@app/services/navigation/view-state.service';
import { UserSettingsService } from '@app/services/settings/user-settings.service';
import { CustomThemeColors, ThemeName, ThemeService } from '@app/services/theme.service';
import { CatalogPrefs } from '@app/modules/catalog/catalog-prefs';
import { ReadingPrefs } from '@app/modules/reading/reading-prefs';
import { ColorInput } from '@app/ui/color-input/color-input';
import { Confirm } from '@app/ui/confirm/confirm';
import { Input } from '@app/ui/input/input';
import { RadioGroup } from '@app/ui/radio-group/radio-group';
import { Select } from '@app/ui/select/select';

/** Личный профиль: учётная запись, способы входа (пароль и OIDC-привязки). */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-profile',
  imports: [
    FormsModule,
    TranslocoPipe,
    NzAlertComponent,
    NzButtonComponent,
    NzCardComponent,
    NzCheckboxComponent,
    NzIconDirective,
    NzInputDirective,
    NzOptionComponent,
    NzSelectComponent,
    NzTagComponent,
    ColorInput,
    Confirm,
    Input,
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
  protected readonly readingPrefs = inject(ReadingPrefs);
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

  constructor() {
    this.displayName = this.user()?.displayName ?? '';
    this.authService.getApiV1AuthMethods().subscribe({
      next: (methods) => this.oidcEnabled.set(methods.oidc === true),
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
