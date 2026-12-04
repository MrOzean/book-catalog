package metadata

import "testing"

func TestHTMLToText(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		value string
		want  string
	}{
		{
			name:  "plain text passthrough",
			value: "  Просто текст без разметки  ",
			want:  "Просто текст без разметки",
		},
		{
			name:  "paragraphs become lines",
			value: "<p>Первый</p><p>Второй</p>",
			want:  "Первый\nВторой",
		},
		{
			name:  "inline tags keep text flow",
			value: "<p>Текст с <b>жирным</b> и <i>курсивом</i></p>",
			want:  "Текст с жирным и курсивом",
		},
		{
			name:  "br breaks line",
			value: "строка<br>другая",
			want:  "строка\nдругая",
		},
		{
			name:  "entities unescaped",
			value: "<p>a &amp; b &lt;tag&gt;</p>",
			want:  "a & b <tag>",
		},
		{
			name:  "empty paragraphs dropped",
			value: "<p>А</p><p></p><p>Б</p>",
			want:  "А\nБ",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := htmlToText(test.value); got != test.want {
				t.Errorf("htmlToText(%q) = %q, want %q", test.value, got, test.want)
			}
		})
	}
}
