import { TestBed } from '@angular/core/testing';
import { FormsModule } from '@angular/forms';
import { Component, signal } from '@angular/core';

import { Textarea } from './textarea';

@Component({
  imports: [Textarea, FormsModule],
  template: `
    <bc-textarea
      label="Заметка"
      [maxLength]="20"
      hint="Ctrl+Enter"
      [(ngModel)]="text"
      (submitted)="saved = saved + 1"
    />
  `
})
class HostComponent {
  readonly text = signal('');
  saved = 0;
}

describe('Textarea (bc-textarea)', () => {
  it('syncs ngModel both ways and counts characters', async () => {
    const fixture = TestBed.createComponent(HostComponent);
    fixture.detectChanges();
    const el = fixture.nativeElement as HTMLElement;
    const textarea = el.querySelector('textarea')!;
    const counter = el.querySelector('.textarea__counter')!;
    expect(counter.textContent?.trim()).toBe('0 / 20');

    textarea.value = 'привет';
    textarea.dispatchEvent(new Event('input'));
    fixture.detectChanges();
    expect(fixture.componentInstance.text()).toBe('привет');
    expect(counter.textContent?.trim()).toBe('6 / 20');

    fixture.componentInstance.text.set('извне');
    await fixture.whenStable();
    fixture.detectChanges();
    expect(textarea.value).toBe('извне');
  });

  it('emits submitted on Ctrl+Enter and exposes the limit to maxlength', () => {
    const fixture = TestBed.createComponent(HostComponent);
    fixture.detectChanges();
    const el = fixture.nativeElement as HTMLElement;
    const textarea = el.querySelector('textarea')!;
    expect(textarea.maxLength).toBe(20);

    textarea.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', ctrlKey: true, cancelable: true }));
    expect(fixture.componentInstance.saved).toBe(1);

    textarea.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));
    expect(fixture.componentInstance.saved).toBe(1);
  });
});
