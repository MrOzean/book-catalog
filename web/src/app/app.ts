import { ChangeDetectionStrategy, Component, inject } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { Router, RouterLink, RouterLinkActive, RouterOutlet } from '@angular/router';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzOptionComponent, NzSelectComponent } from 'ng-zorro-antd/select';

import { AuthStore } from './services/auth/auth-store';
import { DensityService } from './services/density.service';
import { LanguageCode, LanguageService } from './services/i18n/language.service';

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
    NzOptionComponent
  ],
  templateUrl: './app.html',
  styleUrl: './app.scss'
})
export class App {
  protected readonly authStore = inject(AuthStore);
  protected readonly language = inject(LanguageService);
  // Инжекция при старте: сервис применяет сохранённую плотность к <html>.
  protected readonly density = inject(DensityService);
  private readonly router = inject(Router);

  constructor() {
    // Сразу выясняем состояние сессии: в open mode /auth/me вернёт синтетического админа.
    void this.authStore.ensureLoaded();
  }

  protected async logout(): Promise<void> {
    await this.authStore.logout();
    await this.router.navigate(['/login']);
  }

  protected onLanguageChange(lang: string): void {
    this.language.setLanguage(lang as LanguageCode);
  }
}
