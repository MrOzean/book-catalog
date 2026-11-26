import { ChangeDetectionStrategy, Component } from '@angular/core';
import { RouterLink, RouterLinkActive, RouterOutlet } from '@angular/router';

import { TranslocoPipe } from '@jsverse/transloco';

import { JobLauncher } from '../job-launcher';

/** Каркас админки: локальная навигация по разделам и outlet для дочерних страниц. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-admin-layout',
  imports: [RouterOutlet, RouterLink, RouterLinkActive, TranslocoPipe],
  providers: [JobLauncher],
  templateUrl: './admin-layout.html',
  styleUrl: './admin-layout.scss'
})
export class AdminLayout {}
