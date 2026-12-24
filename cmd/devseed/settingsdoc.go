package main

// bigSettings are organisation settings of the size a real organisation keeps: twelve rules in block style.
const bigSettings = `protected_branches:
  - main
  - release/*
credentials:
  github:
    github_app:
      app_id: 12345
held_out:
  recent: 20
rules:
  npm:
    hosts: [registry.npmjs.org]
    allow: ["GET /**"]
  pypi:
    hosts: [pypi.org]
    allow: ["GET /simple/**"]
  shop-staging:
    hosts: [staging.example.com]
    allow: ["GET /**"]
  docs:
    hosts: [docs.example.com]
    allow: ["GET /**"]
    ask: ["DELETE /**"]
  registry:
    hosts: [registry.example.com]
    allow: ["GET /v2/**"]
    ask: ["DELETE /**"]
    credential: registry-key
    inject:
      header: Authorization
      form: "Bearer {secret}"
  mail:
    hosts: [mail.example.com]
    allow: ["POST /send"]
    ask: ["DELETE /**"]
    credential: mail-key
    inject:
      header: Authorization
      form: "Bearer {secret}"
  tracker:
    hosts: [tracker.example.com]
    allow: ["POST /graphql"]
    ask: ["DELETE /**"]
    credential: tracker-key
    inject:
      header: Authorization
      form: "Bearer {secret}"
  chat:
    hosts: [chat.example.com]
    allow: ["POST /api/post"]
    ask: ["DELETE /**"]
    credential: chat-key
    inject:
      header: Authorization
      form: "Bearer {secret}"
  metrics:
    hosts: [metrics.example.com]
    allow: ["GET /api/**"]
  cdn:
    hosts: [cdn.example.com]
    allow: ["GET /**"]
    ask: ["DELETE /**"]
  search:
    hosts: [search.example.com]
    allow: ["POST /query"]
    ask: ["DELETE /**"]
    credential: search-key
    inject:
      header: Authorization
      form: "Bearer {secret}"
  backups:
    hosts: [backups.example.com]
    allow: ["GET /list"]
    ask: ["DELETE /**"]
    credential: backups-key
    inject:
      header: Authorization
      form: "Bearer {secret}"
`
