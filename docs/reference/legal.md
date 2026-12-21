# License and disclaimer

This page holds the license, the usage terms and disclaimer that come with ARTEX, and the
project's origins and prior art. The license and terms text below is upstream's, unchanged.

> [!NOTE]
> **This fork**
> This fork is a derivative work of ARTEX and is distributed under the same AGPL-3.0 license, so the
> obligations below apply to it too: if you modify it and offer it to users over a network, you must
> make the corresponding complete source code available to them. The usage restrictions and
> disclaimer apply unchanged.
>
> Using a Claude subscription through the `claude-oauth` format is additionally subject to
> Anthropic's terms and your plan's terms, which this project cannot grant or waive. Read the warning
> at the top of the [Claude subscription bridge](../claude-oauth/index.md) page before using it; a
> standard API-key profile avoids the question.

## Open source license

This project is licensed under the **GNU Affero General Public License v3.0 (AGPL-3.0)**; see the
[LICENSE](../../LICENSE) file for the full terms.

Anyone may use, modify and distribute this project, but **derivative works must also be open-sourced
under AGPL-3.0**; in particular, **if you modify this project and provide it to users over a
network (for example as an online service), you must make the corresponding complete source code
available to those users**.

> **Important**: the open source license does not restrict how the software is used. The usage
> restrictions and disclaimer below are additional terms from the maintainers.

**ARTEX is an offensive-security tool. Use it only against systems you own, or that you are
explicitly authorized to test (your own lab, your organization's assets, or a bug bounty /
vulnerability disclosure program's targets within its published scope and rules of engagement).
Any use without authorization violates these terms.**

## Permitted use

- Read, learn and study this project's source code;
- Run it against systems you own or in isolated lab environments;
- Run it against authorized bug bounty / vulnerability disclosure targets, within their published
  scope and rules of engagement;
- Academic research and code review.

## Prohibited actions

- Scanning, probing, exploiting or attacking any website, online service or networked system
  without the explicit authorization of its owner;
- Testing outside a program's published scope, or in violation of its rules of engagement;
- Illegal intrusion, data theft, extortion, denial of service, or any destructive or criminal
  activity;
- Any use that violates the laws and regulations of your country or region.

## Compliance responsibility

Users must comply with all laws and regulations of their country or region regarding cybersecurity,
data protection and computer crime. **All legal liability and consequences arising from the use of
this tool are borne by the user.**

## Disclaimer

This project is provided "as is", without any express or implied warranty. The authors and
contributors are not liable for any direct or indirect loss, data loss, system damage or legal
dispute caused by the use of this tool (whether used properly or not). **Downloading, installing or
using this project means you have read, understood and agreed to all of the above terms.**

## About this project

Upstream [ARTEX](https://github.com/BaaRai/ARTEX) is the actively maintained community
continuation of ARTEX, originally by [Autumn-27](https://github.com/Autumn-27). It diverges from the
original with its own features and fixes, tracked in [CHANGELOG.md](../../CHANGELOG.md), under the
same AGPL-3.0 license. The original repository is no longer public, so the link points to the author
profile.

This repository is a fork of [cos7/ARTEX-claude-bughunter](https://github.com/cos7/ARTEX-claude-bughunter),
which adds the `claude-oauth` subscription bridge to upstream ARTEX.

## References and prior art

- [Cairn](https://github.com/oritera/Cairn)
- Approval-details UI inspired by [AegisHook](https://github.com/RuoJi6/AegisHook)
