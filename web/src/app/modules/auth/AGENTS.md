# AGENTS.md — Модуль auth

Экран входа и OIDC-состояния.

```text
  auth/    auth.routes.ts + pages/login/         — вход; кнопка OIDC показывается только
           при oidc=true из GET /api/v1/auth/methods; ошибка OIDC callback приходит
           редиректом с ?error=oidc, конфликт логина (учётка с таким логином уже
           есть, дубликат не создаётся) — с ?error=oidc_login_taken и подсказкой
           привязать OIDC в профиле; уже аутентифицированного (включая open mode)
           страница сразу уводит на returnUrl. Open mode (authStore.isOpenMode,
           id = Nil UUID): топбар не показывает ни имя, ни logout — выходить
           некуда и незачем
```
