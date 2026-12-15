import { ChangeDetectionStrategy, Component, computed, input, output, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzInputDirective } from 'ng-zorro-antd/input';
import { NzModalModule } from 'ng-zorro-antd/modal';
import { NzOptionComponent, NzSelectComponent } from 'ng-zorro-antd/select';
import { NzTreeModule } from 'ng-zorro-antd/tree';
import type { NzTreeNodeOptions } from 'ng-zorro-antd/tree';

import { Select } from '@app/ui/select/select';

/** Лимит значений списочного фильтра на бэкенде (MaxPublicationFilterValues). */
const GENRE_LIMIT = 20;

/**
 * Выбор жанров. Витрина — обычный nz-tree-select (хорошо показывает
 * выбранные теги), но его дропдаун внутри дровера позиционировался криво
 * (CDK считал высоту по полному дереву), а на телефоне неюзабелен — поэтому
 * клик по контролу перехватывается и открывается почти полноэкранная
 * модалка с деревом чекбоксов и поиском.
 *
 * Модель — только коды жанров-листьев (группы значениями не являются,
 * чекбокс группы каскадно выбирает детей, nzCheckStrictly=false). Коды,
 * которых нет в дереве (фасетка обрезана), перед деревом отсекаем.
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-genre-select',
  imports: [
    FormsModule,
    TranslocoPipe,
    NzInputDirective,
    NzModalModule,
    NzOptionComponent,
    NzSelectComponent,
    NzTreeModule,
    Select
  ],
  templateUrl: './genre-select.html',
  styleUrl: './genre-select.scss'
})
export class GenreSelect {
  /** Дерево жанров (группы + жанры) из GenreDictionary. */
  readonly nodes = input.required<NzTreeNodeOptions[]>();
  /** Выбранные коды жанров-листьев. */
  readonly values = input.required<string[]>();
  /** Подпись контрола при пустом выборе. */
  readonly label = input.required<string>();
  readonly disabled = input(false);

  readonly valuesChange = output<string[]>();

  protected readonly open = signal(false);
  protected readonly search = signal('');

  /** Листья дерева как опции витрины: теги показывают названия, не коды. */
  protected readonly leafOptions = computed(() => {
    const leaves: Array<{ key: string; title: string }> = [];
    const walk = (options: NzTreeNodeOptions[]): void => {
      for (const option of options) {
        if (option.children?.length) {
          walk(option.children);
        } else if (option.key) {
          leaves.push({ key: option.key, title: option.title ?? option.key });
        }
      }
    };
    walk(this.nodes());
    return leaves;
  });

  /** Коды жанров-листьев дерева (группы значениями не являются). */
  private readonly leafKeys = computed(() => new Set(this.leafOptions().map((leaf) => leaf.key)));

  /** Коды-листья, присутствующие в дереве: модель nzCheckedKeys. */
  protected readonly checkedKeys = computed(() =>
    this.values().filter((key) => this.leafKeys().has(key))
  );

  /** Лимит жанров исчерпан: неотмеченные листья блокируем, подсказку показываем. */
  protected readonly limitReached = computed(() => this.checkedKeys().length >= GENRE_LIMIT);

  /**
   * Дерево для модалки: при достижении лимита неотмеченные листья блокируем
   * (disabled) — чтобы выбор до 400 «accepts at most 20 values» не доходил.
   * Маппим только при достижении лимита, чтобы лишний раз не пересоздавать
   * массив узлов (nz-tree перерисовывается на новый nzData).
   */
  protected readonly modalNodes = computed(() => {
    if (!this.limitReached()) {
      return this.nodes();
    }
    const selected = new Set(this.checkedKeys());
    const walk = (options: NzTreeNodeOptions[]): NzTreeNodeOptions[] =>
      options.map((option) => ({
        ...option,
        disabled: option.disabled || (!!option.key && !option.children?.length && !selected.has(option.key)),
        children: option.children?.length ? walk(option.children) : undefined
      }));
    return walk(this.nodes());
  });

  /**
   * Клик/нажатие по витрине: глушим открытие дропдауна nz-tree-select
   * (оно и сломано в дровере, и бесполезно на телефоне) и открываем модалку.
   */
  protected onActivate(event: Event): void {
    event.preventDefault();
    event.stopPropagation();
    if (this.disabled()) {
      return;
    }
    this.open.set(true);
  }

  protected onSearch(value: string): void {
    this.search.set(value.trim());
  }

  /**
   * Дерево эмитит полный список отмеченных ключей (с учётом каскада).
   * Отсекаем группы-родителей: модель — только листья. Страховка от лимита:
   * лишнее обрезаем (при штатном UX с disabled-узлами сюда не попадают).
   */
  protected onKeysChange(keys: Array<string | number>): void {
    const leaves = this.leafKeys();
    const next = keys.filter((key) => leaves.has(String(key))).map(String);
    this.valuesChange.emit(next.slice(0, GENRE_LIMIT));
  }
}
