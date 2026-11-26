import { ChangeDetectionStrategy, Component, input } from '@angular/core';

import { TranslocoPipe } from '@jsverse/transloco';

/**
 * Селект каталога с «плавающим» лейблом в духе Material outlined form
 * field: в покое лейбл сидит на месте плейсхолдера (разметка не меняется),
 * при фокусе или выбранном значении уезжает на рамку, мелкий.
 *
 * Оборачивает nz-select (nzMode single/multiple). Детект состояний — чистый
 * CSS: :focus-within и :has(.ant-select-selection-item) (single и multiple
 * рендерят selection-item при выбранном значении).
 *
 * Плейсхолдер у оборачиваемого nz-select не задаём: его роль выполняет
 * лейбл, иначе при пустом значении получим дубль.
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-select',
  imports: [TranslocoPipe],
  templateUrl: './select.html',
  styleUrl: './select.scss'
})
export class Select {
  /** Подпись: в покое — псевдоплейсхолдер, после — мелкий лейбл на рамке. */
  readonly label = input.required<string>();

  /** Обязательное поле: вертикальная метка по левому краю поля. */
  readonly required = input(false);
}
