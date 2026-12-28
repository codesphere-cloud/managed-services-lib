# Changelog

## [0.23.0](https://github.com/codesphere-cloud/managed-services-lib/compare/v0.22.0...v0.23.0) (2026-12-28)


### Features

* add DeleteIfExists and PatchUnchanged, and fix lost errors and warnings ([#98](https://github.com/codesphere-cloud/managed-services-lib/issues/98)) ([1482fc9](https://github.com/codesphere-cloud/managed-services-lib/commit/1482fc9200e802dd1471d4a91fac670f157e0a43))

## [0.22.0](https://github.com/codesphere-cloud/managed-services-lib/compare/v0.21.0...v0.22.0) (2026-12-23)


### ⚠ BREAKING CHANGES

* replace KubernetesClient with the controller-runtime client ([#72](https://github.com/codesphere-cloud/managed-services-lib/issues/72))
* move Kubernetes code into package kube ([#73](https://github.com/codesphere-cloud/managed-services-lib/issues/73))

### Features

* move Kubernetes code into package kube ([#73](https://github.com/codesphere-cloud/managed-services-lib/issues/73)) ([cd37ffe](https://github.com/codesphere-cloud/managed-services-lib/commit/cd37ffeedefc0880cd031170063cc14d5fedad75))
* replace KubernetesClient with the controller-runtime client ([#72](https://github.com/codesphere-cloud/managed-services-lib/issues/72)) ([cf008db](https://github.com/codesphere-cloud/managed-services-lib/commit/cf008db6e839d2d68d4ee816b3b86bcb6490f4d3))

## [0.21.0](https://github.com/codesphere-cloud/managed-services-lib/compare/v0.20.0...v0.21.0) (2026-12-15)


### ⚠ BREAKING CHANGES

* sync CoCo secrets with ESO instead of the secret syncer ([#91](https://github.com/codesphere-cloud/managed-services-lib/issues/91))

### Features

* sync CoCo secrets with ESO instead of the secret syncer ([#91](https://github.com/codesphere-cloud/managed-services-lib/issues/91)) ([40911c1](https://github.com/codesphere-cloud/managed-services-lib/commit/40911c13ac62b8b0eeb23f88acb112491fa157c0))

## [0.20.0](https://github.com/codesphere-cloud/managed-services-lib/compare/v0.19.0...v0.20.0) (2026-12-12)


### Features

* send the confidential workload with backup requests ([#87](https://github.com/codesphere-cloud/managed-services-lib/issues/87)) ([c8f0955](https://github.com/codesphere-cloud/managed-services-lib/commit/c8f0955507d714f9cad507a88fb8f0f68be299b5))


### Bug Fixes

* **deps:** update kubernetes monorepo to v0.37.4 ([#83](https://github.com/codesphere-cloud/managed-services-lib/issues/83)) ([83a4384](https://github.com/codesphere-cloud/managed-services-lib/commit/83a4384edadc6bba7b4415b131c2f3f9cd7a4656))

## [0.19.0](https://github.com/codesphere-cloud/managed-services-lib/compare/v0.18.0...v0.19.0) (2026-12-11)


### Features

* add optional backup encryption key to the store secrets ([#85](https://github.com/codesphere-cloud/managed-services-lib/issues/85)) ([170c1c2](https://github.com/codesphere-cloud/managed-services-lib/commit/170c1c26c84587bdc749406c0d6dbab5c19a7003))

## [0.18.0](https://github.com/codesphere-cloud/managed-services-lib/compare/v0.17.0...v0.18.0) (2026-12-04)


### Features

* sync vHSM secrets into Kubernetes Secrets ([#69](https://github.com/codesphere-cloud/managed-services-lib/issues/69)) ([2d37e62](https://github.com/codesphere-cloud/managed-services-lib/commit/2d37e62171ff7290ab03c4b2dd6151bbe909e4e8))

## [0.17.0](https://github.com/codesphere-cloud/managed-services-lib/compare/v0.16.0...v0.17.0) (2026-12-03)


### Features

* add Base.PatchUnchanged for guarded patches ([#68](https://github.com/codesphere-cloud/managed-services-lib/issues/68)) ([6c0b544](https://github.com/codesphere-cloud/managed-services-lib/commit/6c0b5447d72a520ff96dfbf7e75126660eb9b989))
* add confidential compute building blocks ([#66](https://github.com/codesphere-cloud/managed-services-lib/issues/66)) ([ef9eee3](https://github.com/codesphere-cloud/managed-services-lib/commit/ef9eee38647c8eefc84573dfcc1a055707e8c399))


### Bug Fixes

* **deps:** update kubernetes monorepo to v0.37.3 ([#59](https://github.com/codesphere-cloud/managed-services-lib/issues/59)) ([6827498](https://github.com/codesphere-cloud/managed-services-lib/commit/6827498a72533e6c0060b55ecfdcbd48cc83e51c))
* **deps:** update module github.com/onsi/ginkgo/v2 to v2.35.0 ([#60](https://github.com/codesphere-cloud/managed-services-lib/issues/60)) ([ab33f3e](https://github.com/codesphere-cloud/managed-services-lib/commit/ab33f3e71d97949c9220d6f01aef152c40838ade))

## [0.16.0](https://github.com/codesphere-cloud/managed-services-lib/compare/v0.15.0...v0.16.0) (2026-12-03)


### Features

* **utilization:** Add prometheus client ([#61](https://github.com/codesphere-cloud/managed-services-lib/issues/61)) ([eb18254](https://github.com/codesphere-cloud/managed-services-lib/commit/eb1825422bd42784966c57835856e19478f34e67))


### Bug Fixes

* **test:** adopt mockery v3 ([#62](https://github.com/codesphere-cloud/managed-services-lib/issues/62)) ([374dbdb](https://github.com/codesphere-cloud/managed-services-lib/commit/374dbdb8902606ffcb3cfe54bb045350bc12ed15))

## [0.15.0](https://github.com/codesphere-cloud/managed-services-lib/compare/v0.14.0...v0.15.0) (2026-11-20)


### ⚠ BREAKING CHANGES

* Add `MsName` to backup requests and model grouping ([#57](https://github.com/codesphere-cloud/managed-services-lib/issues/57))

### Features

* Add `MsName` to backup requests and model grouping ([#57](https://github.com/codesphere-cloud/managed-services-lib/issues/57)) ([ce3ebf0](https://github.com/codesphere-cloud/managed-services-lib/commit/ce3ebf089c98b30e125dd4abeea221c5d67bade0))

## [0.14.0](https://github.com/codesphere-cloud/managed-services-lib/compare/v0.13.0...v0.14.0) (2026-11-19)


### Features

* Add name label to service jobs ([#56](https://github.com/codesphere-cloud/managed-services-lib/issues/56)) ([084498a](https://github.com/codesphere-cloud/managed-services-lib/commit/084498ae0a639fe103796db5d9e5f123b2a018fd))
* Add service name to fields ([#54](https://github.com/codesphere-cloud/managed-services-lib/issues/54)) ([6789ac5](https://github.com/codesphere-cloud/managed-services-lib/commit/6789ac53a8e3632fad332cdd1515adddd9bfad52))

## [0.13.0](https://github.com/codesphere-cloud/managed-services-lib/compare/v0.12.0...v0.13.0) (2026-11-11)


### Features

* decode and report the contract's top-level version ([#51](https://github.com/codesphere-cloud/managed-services-lib/issues/51)) ([e1ced11](https://github.com/codesphere-cloud/managed-services-lib/commit/e1ced11e63faef17d47c48dfe71372484dea03ca))


### Bug Fixes

* **deps:** update kubernetes monorepo to v0.37.2 ([#45](https://github.com/codesphere-cloud/managed-services-lib/issues/45)) ([04b3541](https://github.com/codesphere-cloud/managed-services-lib/commit/04b3541bb43b30d236d40d397df54f9e080d3526))

## [0.12.0](https://github.com/codesphere-cloud/managed-services-lib/compare/v0.11.0...v0.12.0) (2026-11-07)


### Features

* report and apply maintenance through the contract ([#48](https://github.com/codesphere-cloud/managed-services-lib/issues/48)) ([e1493ea](https://github.com/codesphere-cloud/managed-services-lib/commit/e1493eac95b3a20892f98a34c2fdf03b48071b7f))


### Bug Fixes

* **deps:** update module github.com/onsi/ginkgo/v2 to v2.34.0 ([#47](https://github.com/codesphere-cloud/managed-services-lib/issues/47)) ([b6cb56c](https://github.com/codesphere-cloud/managed-services-lib/commit/b6cb56c8f85c9cf7c2e85af62456bb18a58bfcab))

## [0.11.0](https://github.com/codesphere-cloud/managed-services-lib/compare/v0.10.0...v0.11.0) (2026-11-02)


### ⚠ BREAKING CHANGES

* report health and utilization in the service status ([#46](https://github.com/codesphere-cloud/managed-services-lib/issues/46))

### Features

* Add a service level `ServiceBackups` component ([#43](https://github.com/codesphere-cloud/managed-services-lib/issues/43)) ([ab4de9c](https://github.com/codesphere-cloud/managed-services-lib/commit/ab4de9c4650e8bca748983cb4e9850b03d313b57))
* report health and utilization in the service status ([#46](https://github.com/codesphere-cloud/managed-services-lib/issues/46)) ([a641e63](https://github.com/codesphere-cloud/managed-services-lib/commit/a641e63e1ec68ebf147bb15f32a17ea92bb4fd16))

## [0.10.0](https://github.com/codesphere-cloud/managed-services-lib/compare/v0.9.0...v0.10.0) (2026-10-15)


### ⚠ BREAKING CHANGES

* type backups with the backup store contract ([#39](https://github.com/codesphere-cloud/managed-services-lib/issues/39))

### Features

* type backups with the backup store contract ([#39](https://github.com/codesphere-cloud/managed-services-lib/issues/39)) ([929f572](https://github.com/codesphere-cloud/managed-services-lib/commit/929f572c99900846d125ed1da51c953e2469e962))


### Bug Fixes

* **deps:** update kubernetes monorepo to v0.37.1 ([#23](https://github.com/codesphere-cloud/managed-services-lib/issues/23)) ([76db79d](https://github.com/codesphere-cloud/managed-services-lib/commit/76db79de10741636c2c1e85527c458e30d14b148))
* **deps:** update module github.com/onsi/ginkgo/v2 to v2.33.1 ([#35](https://github.com/codesphere-cloud/managed-services-lib/issues/35)) ([f7c30c1](https://github.com/codesphere-cloud/managed-services-lib/commit/f7c30c1391d03ee7f355a19d693bc64ba25566ea))
* **deps:** update module github.com/onsi/gomega to v1.44.0 ([#36](https://github.com/codesphere-cloud/managed-services-lib/issues/36)) ([cf6c49e](https://github.com/codesphere-cloud/managed-services-lib/commit/cf6c49e18b3e2a5dcab3f19cf3aef2f2576ac8ca))

## [0.9.0](https://github.com/codesphere-cloud/managed-services-lib/compare/v0.8.0...v0.9.0) (2026-10-10)


### Features

* add OpenTelemetry instrumentation ([#37](https://github.com/codesphere-cloud/managed-services-lib/issues/37)) ([58bfc35](https://github.com/codesphere-cloud/managed-services-lib/commit/58bfc35da1be273745f683fd90891e3863042933))

## [0.8.0](https://github.com/codesphere-cloud/managed-services-lib/compare/v0.7.0...v0.8.0) (2026-08-28)


### ⚠ BREAKING CHANGES

* use object parameters in provider interface

### refac

* use object parameters in provider interface ([9824430](https://github.com/codesphere-cloud/managed-services-lib/commit/98244302f1d738505419399272e420e96879c127))


### Bug Fixes

* **deps:** update module github.com/onsi/gomega to v1.42.1 ([#24](https://github.com/codesphere-cloud/managed-services-lib/issues/24)) ([88cd230](https://github.com/codesphere-cloud/managed-services-lib/commit/88cd230c183e80858de73f6bae0e5fafb9f34308))
* **deps:** update module github.com/onsi/gomega to v1.43.0 ([#32](https://github.com/codesphere-cloud/managed-services-lib/issues/32)) ([dada0bc](https://github.com/codesphere-cloud/managed-services-lib/commit/dada0bc07eee0a35291fd695d854e001e1539d4d))

## [0.7.0](https://github.com/codesphere-cloud/managed-services-lib/compare/v0.6.0...v0.7.0) (2026-08-21)


### ⚠ BREAKING CHANGES

* explicit provider contract ([#15](https://github.com/codesphere-cloud/managed-services-lib/issues/15))

### refac

* explicit provider contract ([#15](https://github.com/codesphere-cloud/managed-services-lib/issues/15)) ([31fe171](https://github.com/codesphere-cloud/managed-services-lib/commit/31fe17195dc7f33b4266681ff50dd2a4518b64ad))


### Bug Fixes

* **deps:** update module github.com/onsi/ginkgo/v2 to v2.32.1 ([#20](https://github.com/codesphere-cloud/managed-services-lib/issues/20)) ([ebdaaa2](https://github.com/codesphere-cloud/managed-services-lib/commit/ebdaaa22241a86448de0591736f39680e57e0582))
* **deps:** update module github.com/stretchr/testify to v1.12.1 ([#25](https://github.com/codesphere-cloud/managed-services-lib/issues/25)) ([632d92b](https://github.com/codesphere-cloud/managed-services-lib/commit/632d92bea38208654855639b76f60ea2bc15d9ed))
* retry jobs in separate pods to retain logs ([#13](https://github.com/codesphere-cloud/managed-services-lib/issues/13)) ([4bc7bc4](https://github.com/codesphere-cloud/managed-services-lib/commit/4bc7bc40864daaa6187adc05120ed64a9c72b792))

## [0.6.0](https://github.com/codesphere-cloud/managed-services-lib/compare/v0.5.0...v0.6.0) (2026-08-04)


### Features

* expose container resources on service jobs ([#11](https://github.com/codesphere-cloud/managed-services-lib/issues/11)) ([fbf7c18](https://github.com/codesphere-cloud/managed-services-lib/commit/fbf7c1883cde6d04b5f73338405879f2804571ab))

## [0.5.0](https://github.com/codesphere-cloud/managed-services-lib/compare/v0.4.0...v0.5.0) (2026-07-22)


### Features

* add image pull secrets support to service job ([d0cc9da](https://github.com/codesphere-cloud/managed-services-lib/commit/d0cc9da7f1bbfdfd52cb75ae508c220c5056d065))


### Bug Fixes

* vulnerability scan findings ([af5e754](https://github.com/codesphere-cloud/managed-services-lib/commit/af5e754c7ba933ded89532d321c6b662752b9a03))

## [0.4.0](https://github.com/codesphere-cloud/managed-services-lib/compare/v0.3.1...v0.4.0) (2026-07-21)


### ⚠ BREAKING CHANGES

* make backups a generic, opt-in provider capability ([#9](https://github.com/codesphere-cloud/managed-services-lib/issues/9))

### Features

* add helpers for k8s jobs and wrappers for backup operations ([#5](https://github.com/codesphere-cloud/managed-services-lib/issues/5)) ([c7ec776](https://github.com/codesphere-cloud/managed-services-lib/commit/c7ec77627d0ee61b0e613dbac559669729d62310))
* make backups a generic, opt-in provider capability ([#9](https://github.com/codesphere-cloud/managed-services-lib/issues/9)) ([81f16e6](https://github.com/codesphere-cloud/managed-services-lib/commit/81f16e6c370a236f662765e52c405c1ca41cbaa1))

## [0.3.1](https://github.com/codesphere-cloud/managed-services-lib/compare/v0.3.0...v0.3.1) (2026-07-15)


### Bug Fixes

* RegisterRoutes provider type parameters not inferrable ([22d8202](https://github.com/codesphere-cloud/managed-services-lib/commit/22d82021c2cfc31a0f2bfd95f5e0029588b43526))

## [0.3.0](https://github.com/codesphere-cloud/managed-services-lib/compare/v0.2.0...v0.3.0) (2026-07-15)


### Features

* allow CreateParams to be any type ([39b447f](https://github.com/codesphere-cloud/managed-services-lib/commit/39b447fba68e4f412eafa2efac25b9473d03c609))

## [0.2.0](https://github.com/codesphere-cloud/managed-services-lib/compare/v0.1.0...v0.2.0) (2026-07-11)


### ⚠ BREAKING CHANGES

* flatten pkg package and prepare for open source ([#3](https://github.com/codesphere-cloud/managed-services-lib/issues/3))

### refac

* flatten pkg package and prepare for open source ([#3](https://github.com/codesphere-cloud/managed-services-lib/issues/3)) ([b5ec8b9](https://github.com/codesphere-cloud/managed-services-lib/commit/b5ec8b9cc1bbfa09603204102a9bb1e9f88fed55))

## 0.1.0 (2026-07-10)


### Features

* initial commit ([a46d2a4](https://github.com/codesphere-cloud/managed-services-lib/commit/a46d2a4b452140f87fe9c57dbf986b070ee0c203))
