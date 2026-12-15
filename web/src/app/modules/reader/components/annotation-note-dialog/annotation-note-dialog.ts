import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { TranslocoPipe } from '@jsverse/transloco';
import { NzModalModule } from 'ng-zorro-antd/modal';

import { Textarea } from '@app/ui/textarea/textarea';
import type { ReaderNoteDraft } from '../../annotation-types';

/** Модалка создания/правки заметки по текстовому выделению. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-reader-annotation-note-dialog',
  imports: [FormsModule, TranslocoPipe, NzModalModule, Textarea],
  templateUrl: './annotation-note-dialog.html',
  styleUrl: './annotation-note-dialog.scss'
})
export class ReaderAnnotationNoteDialog {
  readonly draft = input<ReaderNoteDraft | null>(null);
  readonly draftChange = output<ReaderNoteDraft | null>();
  readonly saved = output<void>();

  protected updateText(text: string): void {
    const draft = this.draft();
    if (draft) {
      this.draftChange.emit({ ...draft, text });
    }
  }
}
