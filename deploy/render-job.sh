#!/usr/bin/env bash
# Prints the manifest of a Job in deploy/jobs for one environment.
#
#   render-job.sh <environment> <template> <name> <image>
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
sed -e "s|NAMESPACE$|roomlock-$1|" -e "s|^  name: NAME$|  name: $3|" -e "s|image: IMAGE$|image: $4|" "$here/jobs/$2"
