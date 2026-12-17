import { ChangeDetectionStrategy, Component } from '@angular/core';

/**
 * Двухколоночная раскладка «Моего чтения»: слева выбор (полки, списки),
 * справа содержимое выбранного пункта. На узком экране колонки складываются.
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-reading-split',
  templateUrl: './reading-split.html',
  styleUrl: './reading-split.scss',
})
export class ReadingSplit {}
