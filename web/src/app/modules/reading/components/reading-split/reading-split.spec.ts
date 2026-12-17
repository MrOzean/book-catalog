import { Component } from '@angular/core';
import { TestBed } from '@angular/core/testing';

import { ReadingSplit } from './reading-split';

@Component({
  imports: [ReadingSplit],
  template: `
    <bc-reading-split>
      <div splitSide class="test-side">Слева</div>
      <div splitContent class="test-content">Справа</div>
    </bc-reading-split>
  `,
})
class Host {}

describe('ReadingSplit', () => {
  it('projects side and content slots into separate columns', () => {
    const fixture = TestBed.createComponent(Host);
    fixture.detectChanges();

    const element = fixture.nativeElement as HTMLElement;
    const side = element.querySelector('.reading-split__side .test-side');
    const content = element.querySelector('.reading-split__content .test-content');
    expect(side?.textContent).toContain('Слева');
    expect(content?.textContent).toContain('Справа');
  });
});
