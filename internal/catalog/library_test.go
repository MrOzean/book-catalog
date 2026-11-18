package catalog

import (
	"strings"
	"testing"
)

func TestCreateLibraryInputValidate(t *testing.T) {
	t.Parallel()

	valid := CreateLibraryInput{
		Name:       "Own books",
		Kind:       LibraryKindBooks,
		SourceType: SourceTypeFolder,
		RootPath:   "library/own",
	}

	tests := []struct {
		name    string
		mutate  func(*CreateLibraryInput)
		wantErr string
	}{
		{
			name: "valid folder library",
		},
		{
			name: "valid INPX library",
			mutate: func(input *CreateLibraryInput) {
				input.SourceType = SourceTypeINPX
				input.CatalogPath = "library/index.inpx"
			},
		},
		{
			name: "valid comic library",
			mutate: func(input *CreateLibraryInput) {
				input.Kind = LibraryKindComics
				input.ParserProfile = ParserProfileManga
			},
		},
		{
			name:    "name is required",
			mutate:  func(input *CreateLibraryInput) { input.Name = "  " },
			wantErr: "name is required",
		},
		{
			name:    "unknown kind",
			mutate:  func(input *CreateLibraryInput) { input.Kind = "audiobooks" },
			wantErr: "kind must be",
		},
		{
			name:    "root path is required",
			mutate:  func(input *CreateLibraryInput) { input.RootPath = "" },
			wantErr: "rootPath is required",
		},
		{
			name: "INPX requires catalog path",
			mutate: func(input *CreateLibraryInput) {
				input.SourceType = SourceTypeINPX
			},
			wantErr: "catalogPath is required",
		},
		{
			name: "folder rejects catalog path",
			mutate: func(input *CreateLibraryInput) {
				input.CatalogPath = "catalog.inpx"
			},
			wantErr: "catalogPath is supported only for INPX libraries",
		},
		{
			name: "book library rejects parser profile",
			mutate: func(input *CreateLibraryInput) {
				input.ParserProfile = ParserProfileComic
			},
			wantErr: "parserProfile is supported only for comic libraries",
		},
		{
			name: "comic library requires parser profile",
			mutate: func(input *CreateLibraryInput) {
				input.Kind = LibraryKindComics
			},
			wantErr: "parserProfile must be",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			input := valid
			if test.mutate != nil {
				test.mutate(&input)
			}

			err := input.validate()
			if test.wantErr == "" {
				if err != nil {
					t.Fatalf("validate() error = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("validate() error = nil, want %q", test.wantErr)
			}
			if !strings.Contains(err.Error(), test.wantErr) {
				t.Errorf("validate() error = %q, want substring %q", err.Error(), test.wantErr)
			}
		})
	}
}
