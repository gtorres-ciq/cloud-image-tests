package main

import (
	"context"
	"fmt"
	computeapi "google.golang.org/api/compute/v1"
	"strings"
)

type ImageResolver interface {
	Resolve(context.Context, string) (string, error)
}
type googleImageResolver struct{ service *computeapi.Service }

func (r *googleImageResolver) Resolve(ctx context.Context, image string) (string, error) {
	path := strings.TrimPrefix(strings.TrimPrefix(image, "https://www.googleapis.com/compute/v1/"), "https://compute.googleapis.com/compute/v1/")
	parts := strings.Split(path, "/")
	if len(parts) != 6 || parts[0] != "projects" || parts[2] != "global" || parts[3] != "images" || parts[4] != "family" || parts[1] == "" || parts[5] == "" {
		return "", fmt.Errorf("invalid image family %q", image)
	}
	if r.service == nil {
		s, err := computeapi.NewService(ctx)
		if err != nil {
			return "", err
		}
		r.service = s
	}
	img, err := r.service.Images.GetFromFamily(parts[1], parts[5]).Context(ctx).Do()
	if err != nil {
		return "", fmt.Errorf("resolve image %s: %w", image, err)
	}
	if img.Name == "" {
		return "", fmt.Errorf("image family %s returned no image name", image)
	}
	return fmt.Sprintf("projects/%s/global/images/%s", parts[1], img.Name), nil
}
func ResolvePlanImages(ctx context.Context, jobs []Job, resolver ImageResolver) ([]Job, error) {
	out := append([]Job(nil), jobs...)
	cache := map[string]string{}
	for i, j := range out {
		if j.Quarantined != "" {
			continue
		}
		if out[i].SourceImage == "" {
			out[i].SourceImage = j.Image
		}
		if !strings.Contains(j.Image, "/images/family/") {
			continue
		}
		pinned, ok := cache[j.Image]
		if !ok {
			var err error
			pinned, err = resolver.Resolve(ctx, j.Image)
			if err != nil {
				return nil, err
			}
			if pinned == "" || strings.Contains(pinned, "/images/family/") {
				return nil, fmt.Errorf("resolver did not return an immutable image for %s", j.Image)
			}
			cache[j.Image] = pinned
		}
		out[i].Image = pinned
	}
	return out, nil
}
