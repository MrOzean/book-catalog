import { ChangeDetectionStrategy, Component, input } from '@angular/core';

import { TranslocoPipe } from '@jsverse/transloco';

/**
 * Поле ввода с «плавающим» лейблом в духе Material outlined form field:
 * в покое лейбл сидит на месте плейсхолдера (разметка не меняется), при
 * фокусе или заполнении уезжает на рамку, мелкий.
 *
 * Оборачивает input[nz-input]. Детект «заполнено» — CSS-селектор
 * :has(input:not(:placeholder-shown)), поэтому у проецируемого input
 * обязателен атрибут placeholder (хотя бы из пробела): без него
 * :placeholder-shown всегда ложен и лейбл будет парить постоянно.
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-input',
  imports: [TranslocoPipe],
  templateUrl: './input.html',
  styleUrl: './input.scss'
})
export class Input {
  /** Подпись: в покое — псевдоплейсхолдер, после — мелкий лейбл на рамке. */
  readonly label = input.required<string>();

  /** Обязательное поле: вертикальная метка по левому краю поля. */
  readonly required = input(false);
}
