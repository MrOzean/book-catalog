import { ChangeDetectionStrategy, Component, inject } from '@angular/core';
import { RouterLink, RouterLinkActive, RouterOutlet } from '@angular/router';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzAlertComponent } from 'ng-zorro-antd/alert';

import { NetworkStatus } from '@app/services/network-status.service';
import { JobLauncher } from '../job-launcher';

/** Каркас админки: локальная навигация по разделам и outlet для дочерних страниц. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-admin-layout',
  imports: [RouterOutlet, RouterLink, RouterLinkActive, TranslocoPipe, NzAlertComponent],
  providers: [JobLauncher],
  templateUrl: './admin-layout.html',
  styleUrl: './admin-layout.scss'
})
export class AdminLayout {
  protected readonly online = inject(NetworkStatus).online;
}
