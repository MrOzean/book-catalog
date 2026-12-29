import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  computed,
  effect,
  inject,
  input,
  output
} from '@angular/core';
import { FormsModule } from '@angular/forms';

import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzCheckboxComponent } from 'ng-zorro-antd/checkbox';
import { NzDrawerModule } from 'ng-zorro-antd/drawer';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzInputDirective } from 'ng-zorro-antd/input';
import { NzMessageService } from 'ng-zorro-antd/message';
import { NzOptionComponent, NzOptionGroupComponent, NzSelectComponent } from 'ng-zorro-antd/select';
import { NzSliderComponent } from 'ng-zorro-antd/slider';

import { ColorInput } from '@app/ui/color-input/color-input';
import { Confirm } from '@app/ui/confirm/confirm';
import { RadioGroup } from '@app/ui/radio-group/radio-group';
import { customFontFaceCss, fontStack, READER_FONTS } from '../../reader-theme';
import {
  COMIC_FIT_WIDTH_MAX,
  COMIC_FIT_WIDTH_MIN,
  COMIC_FIT_WIDTH_STEP,
  PDF_CUSTOM_SCALE_MAX,
  PDF_CUSTOM_SCALE_MIN,
  PDF_CUSTOM_SCALE_STEP,
  customFontNameOf,
  defaultCustomFontName,
  fontFormatOf,
  newCustomFontId,
  READER_CUSTOM_FONT_MAX_BYTES,
  READER_CUSTOM_IMAGE_MAX_CHARS,
  READER_FONT_SIZE_MAX,
  READER_FONT_SIZE_MIN,
  READER_FONT_SIZE_STEP,
  READER_INLINE_SIZE_MAX,
  READER_INLINE_SIZE_MIN,
  READER_INLINE_SIZE_STEP,
  READER_LINE_HEIGHT_MAX,
  READER_LINE_HEIGHT_MIN,
  READER_MARGIN_MAX,
  READER_MARGIN_MIN,
  READER_MARGIN_STEP,
  ReaderBuiltinFont,
  ReaderCustomFont,
  ReaderHeaderMode,
  ReaderFooterMode,
  ReaderPrefsService
} from '../../reader-prefs';

/** Дровер настроек чтения: оформление, типографика, хром и управление вводом. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-reader-settings-drawer',
  imports: [
    FormsModule,
    TranslocoPipe,
    NzButtonComponent,
    NzCheckboxComponent,
    NzDrawerModule,
    NzIconDirective,
    NzInputDirective,
    NzOptionComponent,
    NzOptionGroupComponent,
    NzSelectComponent,
    NzSliderComponent,
    ColorInput,
    Confirm,
    RadioGroup
  ],
  templateUrl: './reader-settings-drawer.html',
  styleUrl: './reader-settings-drawer.scss'
})
export class ReaderSettingsDrawer {
  private readonly message = inject(NzMessageService);
  private readonly transloco = inject(TranslocoService);
  private readonly destroyRef = inject(DestroyRef);
  protected readonly prefsService = inject(ReaderPrefsService);

  readonly open = input(false);
  /** Автоцвета панелей из палитры книги; переопределения хранятся в настройках. */
  readonly chromeVars = input<Record<string, string>>({});
  /** Отключает только типографику движка; общие настройки читалки остаются доступны. */
  readonly typography = input(true);
  /** Постраничный движок комиксов: разворот, направление LTR/RTL и fit. */
  readonly comicLayout = input(false);
  /** PDF-страницы: свой flow, fit, обрезка полей и инверсия цвета. */
  readonly pdfLayout = input(false);

  readonly openChange = output<boolean>();

  protected readonly fontSizeMin = READER_FONT_SIZE_MIN;
  protected readonly fontSizeMax = READER_FONT_SIZE_MAX;
  protected readonly fontSizeStep = READER_FONT_SIZE_STEP;
  protected readonly lineHeightMin = READER_LINE_HEIGHT_MIN;
  protected readonly lineHeightMax = READER_LINE_HEIGHT_MAX;
  protected readonly marginMin = READER_MARGIN_MIN;
  protected readonly marginMax = READER_MARGIN_MAX;
  protected readonly marginStep = READER_MARGIN_STEP;
  protected readonly inlineSizeMin = READER_INLINE_SIZE_MIN;
  protected readonly inlineSizeMax = READER_INLINE_SIZE_MAX;
  protected readonly inlineSizeStep = READER_INLINE_SIZE_STEP;
  protected readonly comicFitWidthMin = COMIC_FIT_WIDTH_MIN;
  protected readonly comicFitWidthMax = COMIC_FIT_WIDTH_MAX;
  protected readonly comicFitWidthStep = COMIC_FIT_WIDTH_STEP;
  protected readonly pdfScaleMin = PDF_CUSTOM_SCALE_MIN;
  protected readonly pdfScaleMax = PDF_CUSTOM_SCALE_MAX;
  protected readonly pdfScaleStep = PDF_CUSTOM_SCALE_STEP;

  /** Встроенные варианты шрифта + системный по имени. */
  protected readonly fontOptions: readonly { value: ReaderBuiltinFont | 'system'; labelKey: string }[] = [
    { value: 'serif', labelKey: 'reader.font.serif' },
    { value: 'sans', labelKey: 'reader.font.sans' },
    { value: 'mono', labelKey: 'reader.font.mono' },
    { value: 'georgia', labelKey: 'reader.font.georgia' },
    { value: 'times', labelKey: 'reader.font.times' },
    { value: 'arial', labelKey: 'reader.font.arial' },
    { value: 'verdana', labelKey: 'reader.font.verdana' },
    { value: 'tahoma', labelKey: 'reader.font.tahoma' },
    { value: 'trebuchet', labelKey: 'reader.font.trebuchet' },
    { value: 'courier', labelKey: 'reader.font.courier' },
    { value: 'system', labelKey: 'reader.font.system' }
  ];

  /** Загруженные пользователем шрифты — отдельной группой в селекте. */
  protected readonly customFontOptions = computed(() =>
    this.prefsService.prefs().customFonts.map((font) => ({
      value: `custom:${font.id}` as const,
      label: font.name
    }))
  );

  constructor() {
    // Пункты селекта и превью рисуются в родительском документе, поэтому все
    // загруженные гарнитуры регистрируем здесь, а не только в iframe книги.
    let fontStyleEl: HTMLStyleElement | null = null;
    effect(() => {
      const fonts = this.prefsService.prefs().customFonts;
      if (typeof document === 'undefined') {
        return;
      }
      if (!this.typography() || !fonts.length) {
        fontStyleEl?.remove();
        fontStyleEl = null;
        return;
      }
      if (!fontStyleEl) {
        fontStyleEl = document.createElement('style');
        fontStyleEl.dataset['readerCustomFonts'] = '';
        document.head.append(fontStyleEl);
      }
      fontStyleEl.textContent = fonts.map((font) => customFontFaceCss(font)).join('\n');
    });
    this.destroyRef.onDestroy(() => fontStyleEl?.remove());
  }

  /** Стек текущего шрифта — для живого предпросмотра в настройках. */
  protected currentFontStack(): string {
    return fontStack(this.prefsService.prefs());
  }

  /** Стек встроенного варианта списка — подпись пункта его же гарнитурой. */
  protected fontStackFor(font: ReaderBuiltinFont): string {
    return READER_FONTS[font];
  }

  /** Множественная загрузка своих шрифтов прямо в браузере (IndexedDB). */
  protected onCustomFontFiles(event: Event): void {
    const input = event.target as HTMLInputElement;
    const files = Array.from(input.files ?? []);
    input.value = '';
    if (!files.length) {
      return;
    }
    const valid: { file: File; format: NonNullable<ReturnType<typeof fontFormatOf>> }[] = [];
    let tooLarge = false;
    for (const file of files) {
      const format = fontFormatOf(file.name);
      if (!format) {
        this.message.warning(this.transloco.translate('reader.customFont.invalid', { name: file.name }));
        continue;
      }
      if (file.size > READER_CUSTOM_FONT_MAX_BYTES) {
        tooLarge = true;
        continue;
      }
      valid.push({ file, format });
    }
    if (tooLarge) {
      this.message.warning(this.transloco.translate('reader.customFont.tooLarge'));
    }
    for (const { file, format } of valid) {
      const reader = new FileReader();
      reader.onload = () => {
        const data = typeof reader.result === 'string' ? reader.result : '';
        if (!data) {
          return;
        }
        const font: ReaderCustomFont = {
          id: newCustomFontId(),
          name: defaultCustomFontName(file.name),
          fileName: file.name,
          format,
          data
        };
        this.prefsService.update({
          customFonts: [...this.prefsService.prefs().customFonts, font],
          font: `custom:${font.id}`
        });
      };
      reader.readAsDataURL(file);
    }
  }

  /** Переименование семейства загруженного шрифта с санитизацией для CSS. */
  protected onCustomFontName(id: string, value: string): void {
    const name = customFontNameOf(value);
    if (name) {
      this.prefsService.updateCustomFont(id, { name });
    }
  }

  protected removeCustomFont(id: string): void {
    this.prefsService.removeCustomFont(id);
  }

  /** Имя системного шрифта — вариант для уже установленных в ОС шрифтов. */
  protected onSystemFontName(value: string): void {
    this.prefsService.update({ systemFontName: value });
  }

  protected changeFontSize(delta: number): void {
    this.prefsService.update({ fontSize: this.prefsService.prefs().fontSize + delta });
  }

  protected headerMode(): ReaderHeaderMode {
    const prefs = this.prefsService.prefs();
    return this.comicLayout() ? prefs.comic.header : prefs.header;
  }

  protected setHeaderMode(header: ReaderHeaderMode): void {
    if (this.comicLayout()) {
      this.prefsService.updateComic({ header });
    } else {
      this.prefsService.update({ header });
    }
  }

  protected footerMode(): ReaderFooterMode {
    const prefs = this.prefsService.prefs();
    return this.comicLayout() ? prefs.comic.footer : prefs.footer;
  }

  protected setFooterMode(footer: ReaderFooterMode): void {
    if (this.comicLayout()) {
      this.prefsService.updateComic({ footer });
    } else {
      this.prefsService.update({ footer });
    }
  }

  /** Файл фон-картинки произвольной темы → dataURL в настройках. */
  protected onCustomImageFile(event: Event): void {
    const input = event.target as HTMLInputElement;
    const file = input.files?.[0];
    input.value = '';
    if (!file || !file.type.startsWith('image/')) {
      return;
    }
    const reader = new FileReader();
    reader.onload = () => {
      const dataUrl = typeof reader.result === 'string' ? reader.result : '';
      if (dataUrl && dataUrl.length <= READER_CUSTOM_IMAGE_MAX_CHARS) {
        this.prefsService.updateCustom({ image: dataUrl });
      }
    };
    reader.readAsDataURL(file);
  }

  /** URL картинки в текстовом поле; dataURL полем не редактируем. */
  protected customImageUrl(): string {
    const image = this.prefsService.prefs().custom.image;
    return image.startsWith('data:') ? '' : image;
  }

  protected onCustomImageUrl(value: string): void {
    this.prefsService.updateCustom({ image: value.trim() });
  }
}
