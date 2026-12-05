import { AfterViewInit, ChangeDetectionStrategy, Component, ElementRef, inject, input } from '@angular/core';

/**
 * Числовое поле с «плавающим» лейблом в духе Material outlined form field:
 * в покое лейбл сидит на месте плейсхолдера (разметка не меняется), при
 * фокусе или заполнении уезжает на рамку, мелкий.
 *
 * Оборачивает nz-input-number. Детект «заполнено» — CSS-селектор
 * :has(input:not(:placeholder-shown)); так как значение выставляется и
 * программно через ngModel (состояние каталога живёт в URL), на DOM-события
 * полагаться нельзя — поэтому обёртка сама ставит внутреннему input
 * placeholder из пробела (см. ngAfterViewInit). nzPlaceHolder у
 * оборачиваемого контрола не задаём: его роль выполняет лейбл.
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-number-input',
  templateUrl: './number-input.html',
  styleUrl: './number-input.scss'
})
export class NumberInput implements AfterViewInit {
  /** Подпись: в покое — псевдоплейсхолдер, после — мелкий лейбл на рамке. */
  readonly label = input.required<string>();

  /** Обязательное поле: вертикальная метка по левому краю поля. */
  readonly required = input(false);

  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);

  ngAfterViewInit(): void {
    // placeholder=" " — маркер для :placeholder-shown (детект заполнения
    // чистым CSS, см. комментарий к классу). nz-input-number без
    // nzPlaceHolder атрибут не выставляет, поэтому ставим сами; его биндинг
    // placeholder перезаписать не сможет — nzPlaceHolder потребитель не
    // задаёт и он не меняется.
    const input = this.host.nativeElement.querySelector('input');
    input?.setAttribute('placeholder', ' ');
    // nz-input-number рендерит input type="text" без inputmode — на
    // телефоне/планшете открывается обычная клавиатура. Числовые поля
    // проекта (год от/до, точный год) целочисленные — просим цифровую
    // клавиатуру; pattern="[0-9]*" — для старых iOS Safari.
    input?.setAttribute('inputmode', 'numeric');
    input?.setAttribute('pattern', '[0-9]*');
  }
}
