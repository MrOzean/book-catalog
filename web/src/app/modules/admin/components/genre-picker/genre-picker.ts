import { ChangeDetectionStrategy, Component, computed, inject, input, output } from '@angular/core';
import { FormsModule } from '@angular/forms';

import { NzOptionComponent, NzSelectComponent } from 'ng-zorro-antd/select';

import { Select } from '@app/ui/select/select';
import { GenresAdminStore } from '../../pages/genres/genres-admin-store';

/** Селект канонического жанра с поиском по локализованному названию. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-genre-picker',
  imports: [FormsModule, NzOptionComponent, NzSelectComponent, Select],
  templateUrl: './genre-picker.html',
  styleUrl: './genre-picker.scss'
})
export class GenrePicker {
  private readonly store = inject(GenresAdminStore);

  readonly label = input.required<string>();
  readonly genreId = input<string>('');
  readonly genreIdChange = output<string>();

  protected readonly options = computed(() =>
    this.store.genreOptions().map((option) => ({
      ...option,
      fullLabel: `${option.group} / ${option.label}`
    }))
  );
}
