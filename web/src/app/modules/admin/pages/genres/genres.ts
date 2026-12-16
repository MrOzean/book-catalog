import { ChangeDetectionStrategy, Component, effect, inject } from '@angular/core';
import { RouterOutlet } from '@angular/router';

import { GenresAdminStore } from './genres-admin-store';
import { NetworkStatus } from '@app/services/network-status.service';

/** Общий каркас раздела жанров: держит справочник для дочерних страниц. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-admin-genres',
  imports: [RouterOutlet],
  providers: [GenresAdminStore],
  templateUrl: './genres.html',
  styleUrl: './genres.scss'
})
export class AdminGenresPage {
  private readonly network = inject(NetworkStatus);
  private readonly store = inject(GenresAdminStore);

  private wasOffline = !this.network.online();

  constructor() {
    if (this.network.online()) {
      this.store.load();
    }
    effect(() => {
      if (!this.network.online()) {
        this.wasOffline = true;
        return;
      }
      if (this.wasOffline) {
        this.wasOffline = false;
        this.store.reload();
      }
    });
  }
}
