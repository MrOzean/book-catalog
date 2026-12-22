import { ChangeDetectionStrategy, Component, DestroyRef, effect, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { NavigationEnd, Router, RouterLink, RouterLinkActive, RouterOutlet } from '@angular/router';

import { TranslocoPipe } from '@jsverse/transloco';
import { filter } from 'rxjs';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzOptionComponent, NzSelectComponent } from 'ng-zorro-antd/select';

import { AuthStore } from './services/auth/auth-store';
import { AddToShelfDrawer } from './ui/add-to-shelf/add-to-shelf-drawer';
import { AddToShelfDrawerState } from './ui/add-to-shelf/add-to-shelf-state';

/** Страница читалки — роут /read/:fileId; '/reading' («Моё чтение») сюда не входит. */
export function isReaderUrl(url: string): boolean {
  return url.startsWith('/read/');
}
import { DensityService } from './services/density.service';
import { LanguageCode, LanguageService } from './services/i18n/language.service';
import { NavigationHistoryService } from './services/navigation/navigation-history.service';
import { ViewStateService } from './services/navigation/view-state.service';
import { UserSettingsService } from './services/settings/user-settings.service';
import { SyncGateway } from './services/sync/sync-gateway.service';
import { ThemeService } from './services/theme.service';
import { VersionCheckService } from './services/version-check.service';

@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-root',
  imports: [
    RouterOutlet,
    RouterLink,
    RouterLinkActive,
    FormsModule,
    TranslocoPipe,
    NzButtonComponent,
    NzIconDirective,
    NzSelectComponent,
    NzOptionComponent,
    AddToShelfDrawer
  ],
  templateUrl: './app.html',
  styleUrl: './app.scss'
})
export class App {
  protected readonly authStore = inject(AuthStore);
  protected readonly language = inject(LanguageService);
  // Инжекция при старте: сервис применяет сохранённую плотность к <html>.
  protected readonly density = inject(DensityService);
  // То же для темы: дублирует раннее применение инлайн-скриптом index.html.
  protected readonly theme = inject(ThemeService);
  private readonly userSettings = inject(UserSettingsService);
  private readonly viewState = inject(ViewStateService);
  // Инжекция при старте: сервис слушает историю навигации с первой страницы.
  private readonly navigationHistory = inject(NavigationHistoryService);
  private readonly sync = inject(SyncGateway);
  protected readonly versionCheck = inject(VersionCheckService);
  protected readonly shelfDrawer = inject(AddToShelfDrawerState);
  private readonly router = inject(Router);

  /** На странице входа кнопка «Войти» бессмысленна — прячем её. */
  protected readonly isLoginPage = signal(this.router.url.startsWith('/login'));

  // Читалка занимает весь вьюпорт: shell переключается в full-bleed.
  // Префикс — именно '/read/' (роут /read/:fileId): голое '/read' ловило
  // бы и '/reading' («Моё чтение»), пряча topbar и ломая вёрстку.
  protected readonly isReaderPage = signal(isReaderUrl(this.router.url));

  constructor() {
    // Периодически сверяем сборку с серверной: при расхождении покажем баннер.
    this.versionCheck.start();

    this.router.events
      .pipe(
        filter((event): event is NavigationEnd => event instanceof NavigationEnd),
        takeUntilDestroyed()
      )
      .subscribe((event) => {
        this.isLoginPage.set(event.urlAfterRedirects.startsWith('/login'));
        this.isReaderPage.set(isReaderUrl(event.urlAfterRedirects));
      });

    // Читалка full-bleed: гасим скролл самого документа, иначе тач-жест
    // на телефоне «утаскивает» читалку, оголяя фон (см. body.bc-reader-open
    // в styles.scss). Класс живёт на body, чтобы правило работало глобально.
    effect(() => {
      document.body.classList.toggle('bc-reader-open', this.isReaderPage());
    });
    inject(DestroyRef).onDestroy(() => document.body.classList.remove('bc-reader-open'));

    // Настройки, изменённые на другом устройстве, применяем по мере pull.
    this.sync.onDidApply((event) => {
      if (event.entityType === 'settings' && typeof event.data === 'object' && event.data !== null) {
        void this.userSettings
          .applyRemoteSettings(event.userId, event.data as Record<string, unknown>)
          .then(async () => {
            await this.applySavedLanguage();
            await this.viewState.syncFromUserSettings();
          });
      }
    });

    // Сразу выясняем состояние сессии: в open mode /auth/me вернёт синтетического админа.
    void this.authStore.ensureLoaded().then(async () => {
      await this.userSettings.load();
      await this.applySavedLanguage();
      await this.viewState.syncFromUserSettings();
      // Единый cursor-sync прогресса, аннотаций и настроек (M3).
      void this.sync.start();
    });
  }

  private async applySavedLanguage(): Promise<void> {
    // Язык из профиля приоритетнее localStorage: на новом устройстве
    // интерфейс сразу на привычном языке.
    const saved = await this.userSettings.uiLanguage();
    if ((saved === 'ru' || saved === 'en') && saved !== this.language.current()) {
      this.language.setLanguage(saved);
    }
  }

  protected async logout(): Promise<void> {
    // Best-effort дожим отложенных правок, пока сессия ещё валидна;
    // при офлайне/таймауте outbox остаётся до следующего входа.
    await this.sync.flushBeforeLogout();
    await this.authStore.logout();
    this.sync.reset();
    this.userSettings.reset();
    await this.router.navigate(['/login']);
  }

  protected onLanguageChange(lang: string): void {
    this.language.setLanguage(lang as LanguageCode);
    // Для авторизованного пользователя выбор дополнительно уезжает в профиль.
    void this.userSettings.saveUiLanguage(lang);
  }

  /** Клик по пункту главного меню: в режиме «сбрасывать через меню» чистим снимок раздела. */
  protected onMenuNavigate(url: string): void {
    this.viewState.onMenuNavigate(url);
  }
}
