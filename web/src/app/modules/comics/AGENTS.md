# AGENTS.md — Модуль comics

Каталог комиксов и манги `/comics`. Серверные контракты и сканер — [docs/agents/comics.md](../../../../../docs/agents/comics.md); читалка — [reader/AGENTS.md](../reader/AGENTS.md).

```text
comics/  comics.routes.ts + comics-query.ts (всё состояние списка в URL:
         view=series|issues, search, libraryId, medium=comic|manga,
         повторяемые фильтры ComicInfo publisher/imprint/ageRating/
         comicFormat/storyArc/character/team/location/writer/artist/
         inker/colorist/letterer/editor/translator/issueKind/
         readingDirection, specialOnly, yearMin/yearMax, hideRead,
         readingStatus[], sort/order/page; ViewStateLocator 'comics';
         seriesRequestParams / issuesRequestParams — мапперы в API)
         comic-issue-label.ts — подпись выпуска (глава / том+номер / номер)
         components/comic-filters-drawer/ — дровер фильтров (основные,
         метаданные ComicInfo и сворачиваемый <details> «Создатели и мир»);
         контент монтируется только при open=true, чтобы закрытый дровер
         не слал 15 запросов фасетов; подсказки — bc-suggest-input
         source="comics" (/api/v1/comics/filters)
         pages/comics/ — переключатели «Серии/Выпуски» (bc-radio-group) и
         «Все/Комиксы/Манга», сортировка, быстрый hideRead, кнопка «Фильтры»
         с бейджем, bc-filter-chips. Режим серий — сетка серий с обложками
         (series.coverFileId), бейджем «Манга» и переходом на
         /comics/series/:seriesId?returnTo=… через ComicsService.getApiV1ComicsSeries.
         Режим выпусков — сетка bc-publication-card через
         ComicsService.getApiV1ComicsIssues (поиск по ComicInfo и статусам
         чтения выпусков). 400/409 показываются тостом backendErrorMessage.
         pages/comic-series/ — карточка серии: обложка, метаданные, бейдж
         «Манга», прогресс readPages/totalPages, кнопка «Продолжить серию»
         (nextUnreadFileId, иначе первый доступный выпуск), фильтр по тому,
         missingIssues, список выпусков в порядке чтения с бейджами прочитано/%.
```

Все API-запросы — только через сгенерированный `ComicsService`. Ссылки на читалку строятся через `readerLink` из `modules/reader/readable-formats`. На странице книжной публикации `/catalog/:id` при наличии `publication.comic.seriesId` серия ссылается на `/comics/series/:seriesId`.
